package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/japanese"
	"github.com/thisizaro/kioku/internal/store"
)

// Read models for the dashboard (ARCHITECTURE 12.1). They only read: opening a page never
// starts a lesson or changes the streak.

// TodayView is the dashboard's front page.
type TodayView struct {
	Name                  string
	Date                  domain.Date
	Streak                domain.Streak
	DueToday, DueTomorrow int // due tomorrow includes today's
	Course                *CourseUnit
	Last                  *LastSession
}

// WordRow is one word in the word list.
type WordRow struct {
	Word, Reading, Meaning, State string
	NextReview                    domain.Date
	Lapses                        int
}

// WordList is a page of words with how many match and how many the learner has.
type WordList struct {
	Rows            []WordRow
	Matching, Total int
}

// UnitRow is one week of the plan page.
type UnitRow struct {
	Week               int
	Situation, CanDo   string
	Checkpoint, Status string
	GrammarPoints      []string
	TargetWords        int
	CompletedOn        domain.Date // zero unless done
}

// PlanView is the plan page.
type PlanView struct {
	Title, Goal string
	Start, End  domain.Date
	Units       []UnitRow
	Course      *CourseUnit // nil when every unit is done
}

// SessionLogRow is one finished lesson.
type SessionLogRow struct {
	Date         domain.Date
	Minutes      int
	Mode, Status string
	Summary      string
	Stretch      *float64 // longest Japanese stretch, minutes; nil if not reported
	Switches     *int     // English switches; nil if not reported
}

// Dashboard limits.
const (
	wordPage       = 100
	mistakePage    = 200
	sessionLogDays = 90
)

// WordFilters are the word list's filters.
var WordFilters = []string{"due", "learning", "mature", "lapsed"}

// read runs f in a transaction with the learner locked, as the MCP reads do (DEC-0040).
func (l *Lessons) read(ctx context.Context, userID uuid.UUID, what string, f func(tx store.Tx, user store.User, loc *time.Location, today domain.Date) error) error {
	err := l.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return err
		}
		loc, err := domain.Location(user.Timezone)
		if err != nil {
			return fmt.Errorf("user time zone: %w", err)
		}
		return f(tx, user, loc, domain.LocalDate(l.Clock.Now(), loc))
	})
	if err != nil {
		return fmt.Errorf("%s: %w", what, err)
	}
	return nil
}

// Today builds the front page.
func (l *Lessons) Today(ctx context.Context, userID uuid.UUID) (TodayView, error) {
	var v TodayView
	err := l.read(ctx, userID, "today", func(tx store.Tx, user store.User, loc *time.Location, today domain.Date) error {
		v.Name, v.Date = user.DisplayName, today
		days, err := tx.PracticeDays(ctx, user.ID)
		if err != nil {
			return err
		}
		v.Streak = domain.StreakOf(days, today)
		if _, v.DueToday, err = tx.DueCards(ctx, user.ID, today.AddDays(1).Start(loc), 0); err != nil {
			return err
		}
		if _, v.DueTomorrow, err = tx.DueCards(ctx, user.ID, today.AddDays(2).Start(loc), 0); err != nil {
			return err
		}
		if v.Course, err = courseOf(ctx, tx, user.ID, today); err != nil {
			return err
		}
		last, notes, err := tx.LastFinishedSession(ctx, user.ID, uuid.Nil)
		switch {
		case err == nil:
			v.Last = &LastSession{Date: last.LocalDate, DaysAgo: today.Sub(last.LocalDate), Summary: notes.Summary,
				NextPlan: notes.NextPlan, GoodSentences: notes.GoodSentences, LongestJPStretchMin: notes.LongestJPStretchMin,
				EnglishSwitches: notes.EnglishSwitches}
		case !errors.Is(err, store.ErrNotFound):
			return err
		}
		return nil
	})
	return v, err
}

// wordQuery turns what the learner typed into a store query: kanji, kana, romaji or English.
func wordQuery(query string) store.WordQuery {
	if isLatin(query) {
		// Also the written form itself: some words are written in Latin letters, such as OK.
		return store.WordQuery{Surface: japanese.NormalizeSurface(query), Meaning: query, Readings: japanese.RomajiReadings(query)}
	}
	return store.WordQuery{Surface: japanese.NormalizeSurface(query), Readings: []string{japanese.NormalizeReading(query)}}
}

// WordList lists the learner's words: a search when query is given, else filtered by kind
// ("" for all).
func (l *Lessons) WordList(ctx context.Context, userID uuid.UUID, query, filter string) (WordList, error) {
	query = strings.TrimSpace(query)
	if store.HasNUL(query, filter) {
		return WordList{}, bad("q", "contains a NUL character")
	}
	if filter != "" && !slices.Contains(WordFilters, filter) {
		return WordList{}, bad("filter", "must be "+strings.Join(WordFilters, ", "))
	}
	if n := len([]rune(query)); n > maxQueryRunes {
		return WordList{}, bad("q", fmt.Sprintf("must be at most %d characters", maxQueryRunes))
	}
	var out WordList
	err := l.read(ctx, userID, "word list", func(tx store.Tx, user store.User, loc *time.Location, today domain.Date) error {
		var found []store.WordCard
		var err error
		if query != "" {
			found, out.Total, err = tx.SearchWords(ctx, user.ID, wordQuery(query), wordPage)
			out.Matching = len(found)
		} else {
			found, out.Matching, err = tx.ListWords(ctx, user.ID, store.WordFilter{Kind: filter,
				DueBefore: today.AddDays(1).Start(loc), MatureStability: matureStability}, wordPage)
		}
		if err != nil {
			return err
		}
		if query == "" {
			if _, out.Total, err = tx.ListWords(ctx, user.ID, store.WordFilter{}, 0); err != nil {
				return err
			}
		}
		out.Rows = make([]WordRow, len(found))
		for i, f := range found {
			out.Rows[i] = WordRow{Word: f.Word.SurfaceNorm, Reading: f.Word.Reading, Meaning: f.Word.Meaning,
				State: stateNames[min(max(int(f.Card.State), 0), 3)], NextReview: domain.LocalDate(f.Card.Due, loc),
				Lapses: int(min(f.Card.Lapses, 1<<20))}
		}
		return nil
	})
	return out, err
}

// MistakeList lists every pattern: active, improving, then fixed.
func (l *Lessons) MistakeList(ctx context.Context, userID uuid.UUID) ([]FocusMistake, error) {
	var out []FocusMistake
	err := l.read(ctx, userID, "mistake list", func(tx store.Tx, user store.User, _ *time.Location, _ domain.Date) error {
		ms, err := tx.ListMistakes(ctx, user.ID, mistakePage)
		for _, m := range ms {
			out = append(out, FocusMistake{Key: m.Key, Category: m.Category, Description: m.Description, ExampleWrong: m.ExampleWrong,
				ExampleRight: m.ExampleRight, Status: m.Status, Errors: m.Errors})
		}
		return err
	})
	return out, err
}

// PlanView shows the active plan, or nil without one.
func (l *Lessons) PlanView(ctx context.Context, userID uuid.UUID) (*PlanView, error) {
	var out *PlanView
	err := l.read(ctx, userID, "plan", func(tx store.Tx, user store.User, loc *time.Location, today domain.Date) error {
		p, units, err := tx.ActivePlan(ctx, user.ID)
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		v := &PlanView{Title: p.Title, Goal: p.Goal, Start: p.StartDate, End: p.StartDate.AddDays(7*len(units) - 1)}
		for _, u := range units {
			row := UnitRow{Week: u.Week, Situation: u.Situation, CanDo: u.CanDo, Checkpoint: u.Checkpoint, Status: u.Status,
				GrammarPoints: u.GrammarPoints, TargetWords: u.TargetWords}
			if !u.CompletedAt.IsZero() {
				row.CompletedOn = domain.LocalDate(u.CompletedAt, loc)
			}
			v.Units = append(v.Units, row)
		}
		if v.Course, err = courseOf(ctx, tx, user.ID, today); err != nil {
			return err
		}
		out = v
		return nil
	})
	return out, err
}

// SessionLog lists the finished lessons of the last 90 days, newest first.
func (l *Lessons) SessionLog(ctx context.Context, userID uuid.UUID) ([]SessionLogRow, error) {
	var out []SessionLogRow
	err := l.read(ctx, userID, "session log", func(tx store.Tx, user store.User, _ *time.Location, today domain.Date) error {
		rows, err := tx.SessionRows(ctx, user.ID, today.AddDays(1-sessionLogDays), today)
		if err != nil {
			return err
		}
		for _, r := range slices.Backward(rows) {
			row := SessionLogRow{Date: r.Session.LocalDate, Minutes: r.Session.Minutes, Mode: r.Session.Mode, Status: r.Session.Status,
				Summary: r.Notes.Summary}
			if s := r.Notes.LongestJPStretchMin; s > 0 {
				row.Stretch = &s
			}
			if s := r.Notes.EnglishSwitches; s >= 0 {
				row.Switches = &s
			}
			out = append(out, row)
		}
		return nil
	})
	return out, err
}
