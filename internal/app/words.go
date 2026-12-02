package app

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/japanese"
	"github.com/thisizaro/kioku/internal/srs"
	"github.com/thisizaro/kioku/internal/store"
)

// WordInput is a word Claude taught.
type WordInput struct {
	Word, Reading, Meaning string
	ExampleJA, ExampleEN   string
	PartOfSpeech           string
	Tags                   []string
}

// NewWord is a word saved for the first time.
type NewWord struct {
	Word        string
	FirstReview domain.Date
}

// KnownWord is a word that was already saved.
type KnownWord struct {
	Word       string
	FirstSeen  domain.Date
	Encounters int
}

// Added is the result of Add.
type Added struct {
	SessionID uuid.UUID
	New       []NewWord
	Known     []KnownWord
}

// Words saves and finds learned words.
type Words struct {
	DB       store.DB
	Clock    clock.Clock
	Sessions *Sessions
}

// Add saves words taught in a lesson. A new word is first due tomorrow; a known word keeps
// its schedule and counts one more encounter if it comes back in a later lesson.
func (w *Words) Add(ctx context.Context, userID uuid.UUID, sessionID string, words []WordInput) (Added, error) {
	var out Added
	err := w.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return err
		}
		ses, err := w.Sessions.Resolve(ctx, tx, user, sessionID, ForWrite)
		if err != nil {
			return err
		}
		out, err = w.AddIn(ctx, tx, user, ses, words)
		return err
	})
	if err != nil {
		return Added{}, fmt.Errorf("add words: %w", err)
	}
	return out, nil
}

// AddIn is Add inside the caller's transaction, for end_session.
func (w *Words) AddIn(ctx context.Context, tx store.Tx, user store.User, ses store.Session, words []WordInput) (Added, error) {
	loc, err := domain.Location(user.Timezone)
	if err != nil {
		return Added{}, fmt.Errorf("user time zone: %w", err)
	}
	now := w.Clock.Now()
	today := domain.LocalDate(now, loc)
	unit, err := currentUnitID(ctx, tx, user.ID)
	if err != nil {
		return Added{}, err
	}
	out := Added{SessionID: ses.ID}
	// The same word twice in one call is saved once, with the details of every copy.
	var order []string
	merged := map[string]WordInput{}
	for i, in := range words {
		if store.HasNUL(append([]string{in.Word, in.Reading, in.Meaning, in.ExampleJA, in.ExampleEN, in.PartOfSpeech}, in.Tags...)...) {
			return Added{}, &domain.KiokuError{Field: fmt.Sprintf("words[%d]", i), Message: "contains a NUL character"}
		}
		surface, reading := japanese.NormalizeSurface(in.Word), japanese.NormalizeReading(in.Reading)
		if surface == "" || reading == "" {
			return Added{}, &domain.KiokuError{Field: fmt.Sprintf("words[%d]", i), Message: "word and reading must contain more than punctuation"}
		}
		first, seen := merged[surface]
		if !seen {
			order = append(order, surface)
			merged[surface] = in
			continue
		}
		first.ExampleJA = cmp.Or(first.ExampleJA, in.ExampleJA)
		first.ExampleEN = cmp.Or(first.ExampleEN, in.ExampleEN)
		first.PartOfSpeech = cmp.Or(first.PartOfSpeech, in.PartOfSpeech)
		merged[surface] = first
	}
	for _, surface := range order {
		in := merged[surface]
		reading := japanese.NormalizeReading(in.Reading)
		saved, inserted, err := tx.UpsertWord(ctx, store.Word{
			ID: uuid.New(), UserID: user.ID, Surface: strings.TrimSpace(in.Word), SurfaceNorm: surface,
			Reading: strings.TrimSpace(in.Reading), ReadingNorm: reading, Meaning: strings.TrimSpace(in.Meaning),
			PartOfSpeech: in.PartOfSpeech, ExampleJA: in.ExampleJA, ExampleEN: in.ExampleEN, Tags: in.Tags,
			Source: "conversation", Encounters: 1, FirstSessionID: ses.ID, PlanUnitID: unit, CreatedAt: now, UpdatedAt: now,
		}, ses.StartedAt)
		if err != nil {
			return Added{}, err
		}
		if !inserted {
			out.Known = append(out.Known, KnownWord{Word: surface, FirstSeen: domain.LocalDate(saved.CreatedAt, loc), Encounters: saved.Encounters})
			continue
		}
		card := toStoreCard(srs.NewCard(today, loc))
		card.ID, card.UserID, card.WordID = uuid.New(), user.ID, saved.ID
		if err := tx.CreateCard(ctx, card); err != nil {
			return Added{}, err
		}
		out.New = append(out.New, NewWord{Word: surface, FirstReview: today.AddDays(1)})
	}
	return out, nil
}

// Found is one search result.
type Found struct {
	Word, Reading, Meaning string
	FirstSeen              domain.Date
	State                  string // new, learning, review or relearning
	NextReview             domain.Date
	Lapses                 int
}

// SearchResult is the result of Search.
type SearchResult struct {
	TotalWords int
	Results    []Found
}

const (
	defaultSearchLimit = 8
	maxSearchLimit     = 20
	maxQueryRunes      = 60
)

var stateNames = []string{"new", "learning", "review", "relearning"}

// Search finds the learner's words by kanji, kana, romaji or English, exact matches first.
func (w *Words) Search(ctx context.Context, userID uuid.UUID, query string, limit int) (SearchResult, error) {
	query = strings.TrimSpace(query)
	if store.HasNUL(query) {
		return SearchResult{}, &domain.KiokuError{Field: "query", Message: "contains a NUL character"}
	}
	if n := len([]rune(query)); n < 1 || n > maxQueryRunes {
		return SearchResult{}, &domain.KiokuError{Field: "query", Message: fmt.Sprintf("must be 1 to %d characters", maxQueryRunes)}
	}
	if limit < 0 || limit > maxSearchLimit {
		return SearchResult{}, &domain.KiokuError{Field: "limit", Message: fmt.Sprintf("must be 1 to %d", maxSearchLimit)}
	}
	if limit == 0 {
		limit = defaultSearchLimit
	}
	var q store.WordQuery
	if isLatin(query) {
		// Also the written form itself: some words are written in Latin letters, such as OK.
		q = store.WordQuery{Surface: japanese.NormalizeSurface(query), Meaning: query, Readings: japanese.RomajiReadings(query)}
	} else {
		q = store.WordQuery{Surface: japanese.NormalizeSurface(query), Readings: []string{japanese.NormalizeReading(query)}}
	}
	var out SearchResult
	err := w.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return err
		}
		loc, err := domain.Location(user.Timezone)
		if err != nil {
			return fmt.Errorf("user time zone: %w", err)
		}
		found, total, err := tx.SearchWords(ctx, user.ID, q, limit)
		if err != nil {
			return err
		}
		out.TotalWords = total
		for _, f := range found {
			out.Results = append(out.Results, Found{
				Word: f.Word.SurfaceNorm, Reading: f.Word.Reading, Meaning: f.Word.Meaning,
				FirstSeen: domain.LocalDate(f.Word.CreatedAt, loc), State: stateNames[min(max(int(f.Card.State), 0), 3)],
				NextReview: domain.LocalDate(f.Card.Due, loc), Lapses: int(min(f.Card.Lapses, 1<<20)),
			})
		}
		return nil
	})
	if err != nil {
		return SearchResult{}, fmt.Errorf("search words: %w", err)
	}
	return out, nil
}

// isLatin reports whether the query is written in Latin letters: English or romaji.
func isLatin(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.In(r, unicode.Han, unicode.Hiragana, unicode.Katakana) || (r >= 0xFF00 && r <= 0xFFEF && !unicode.IsLetter(r))
	})
}

// ReviewInput is one review Claude graded.
type ReviewInput struct {
	Word, Result, Mode, Note string
}

// ReviewDone is a review that changed the schedule.
type ReviewDone struct {
	Word         string
	Result       string
	NextReview   domain.Date
	IntervalDays int
}

// Recorded is the result of Record.
type Recorded struct {
	SessionID  uuid.UUID
	Done       []ReviewDone
	Duplicates []string // already graded in this lesson, or taught in it
	Unknown    []string // not in the word list
}

// Reviews records graded reviews.
type Reviews struct {
	DB        store.DB
	Clock     clock.Clock
	Sessions  *Sessions
	Scheduler *srs.Scheduler
}

// Record applies graded reviews with FSRS. Each word counts once per lesson.
func (r *Reviews) Record(ctx context.Context, userID uuid.UUID, sessionID string, reviews []ReviewInput) (Recorded, error) {
	var out Recorded
	err := r.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return err
		}
		ses, err := r.Sessions.Resolve(ctx, tx, user, sessionID, ForWrite)
		if err != nil {
			return err
		}
		out, err = r.RecordIn(ctx, tx, user, ses, reviews)
		return err
	})
	if err != nil {
		return Recorded{}, fmt.Errorf("record reviews: %w", err)
	}
	return out, nil
}

var modes = []string{"production", "woven", "recognition_voice"}

// RecordIn is Record inside the caller's transaction, for end_session.
func (r *Reviews) RecordIn(ctx context.Context, tx store.Tx, user store.User, ses store.Session, reviews []ReviewInput) (Recorded, error) {
	loc, err := domain.Location(user.Timezone)
	if err != nil {
		return Recorded{}, fmt.Errorf("user time zone: %w", err)
	}
	type item struct {
		in   ReviewInput
		norm string
	}
	items := make([]item, 0, len(reviews))
	for i, in := range reviews {
		if _, err := srs.RatingFor(in.Result); err != nil {
			return Recorded{}, &domain.KiokuError{Field: fmt.Sprintf("reviews[%d].result", i), Message: "must be recalled, recalled_with_hint or failed"}
		}
		if in.Mode == "" {
			in.Mode = "production"
		}
		if !slices.Contains(modes, in.Mode) {
			return Recorded{}, &domain.KiokuError{Field: fmt.Sprintf("reviews[%d].mode", i), Message: "must be production, woven or recognition_voice"}
		}
		norm := japanese.NormalizeSurface(in.Word)
		if store.HasNUL(in.Note) {
			return Recorded{}, &domain.KiokuError{Field: fmt.Sprintf("reviews[%d].note", i), Message: "contains a NUL character"}
		}
		if norm == "" || store.HasNUL(in.Word) {
			return Recorded{}, &domain.KiokuError{Field: fmt.Sprintf("reviews[%d].word", i), Message: "must be a word, not only punctuation"}
		}
		items = append(items, item{in, norm})
	}
	// One order for locking cards, whatever order Claude sent them in.
	slices.SortStableFunc(items, func(a, b item) int { return strings.Compare(a.norm, b.norm) })
	out := Recorded{SessionID: ses.ID}
	now := r.Clock.Now()
	seen := map[string]bool{}
	for _, it := range items {
		if seen[it.norm] {
			out.Duplicates = append(out.Duplicates, it.norm)
			continue
		}
		seen[it.norm] = true
		wc, err := tx.WordCard(ctx, user.ID, it.norm)
		if errors.Is(err, store.ErrNotFound) {
			out.Unknown = append(out.Unknown, it.norm)
			continue
		}
		if err != nil {
			return Recorded{}, err
		}
		if wc.Word.FirstSessionID == ses.ID { // taught in this lesson: first review is tomorrow
			out.Duplicates = append(out.Duplicates, it.norm)
			continue
		}
		next, log, err := r.Scheduler.Review(toSRSCard(wc.Card), now, it.in.Result, loc)
		if err != nil {
			return Recorded{}, err
		}
		card := toStoreCard(next)
		card.ID, card.UserID, card.WordID = wc.Card.ID, user.ID, wc.Word.ID
		err = tx.Savepoint(ctx, func(tx store.Tx) error {
			if err := tx.UpdateCard(ctx, card); err != nil {
				return err
			}
			return tx.CreateReviewLog(ctx, store.ReviewLog{
				ID: uuid.New(), UserID: user.ID, CardID: card.ID, SessionID: ses.ID, Result: it.in.Result, Mode: it.in.Mode,
				Rating: int(log.Rating), Note: it.in.Note, ReviewedAt: now, State: int8(next.State), Due: next.Due,
				Stability: next.Stability, Difficulty: next.Difficulty, ScheduledDays: next.ScheduledDays,
				RemainingSteps: next.RemainingSteps,
			})
		})
		if errors.Is(err, store.ErrDuplicate) {
			out.Duplicates = append(out.Duplicates, it.norm)
			continue
		}
		if err != nil {
			return Recorded{}, err
		}
		out.Done = append(out.Done, ReviewDone{Word: it.norm, Result: it.in.Result,
			NextReview: domain.LocalDate(next.Due, loc), IntervalDays: srs.IntervalDays(next, loc)})
	}
	return out, nil
}

func toSRSCard(c store.Card) srs.Card {
	return srs.Card{Due: c.Due, Stability: c.Stability, Difficulty: c.Difficulty, ScheduledDays: c.ScheduledDays,
		Reps: c.Reps, Lapses: c.Lapses, State: srs.State(c.State), LastReview: c.LastReview, RemainingSteps: c.RemainingSteps}
}

func toStoreCard(c srs.Card) store.Card {
	return store.Card{Due: c.Due, Stability: c.Stability, Difficulty: c.Difficulty, ScheduledDays: c.ScheduledDays,
		Reps: c.Reps, Lapses: c.Lapses, State: int8(c.State), LastReview: c.LastReview, RemainingSteps: c.RemainingSteps}
}
