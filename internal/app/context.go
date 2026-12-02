package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/srs"
	"github.com/thisizaro/kioku/internal/store"
)

const (
	dueCandidates   = 200 // ARCHITECTURE 9.2: rank at most this many due cards
	matureStability = 21
)

// Lessons is every use case of a lesson, sharing one store and clock.
type Lessons struct {
	DB       store.DB
	Clock    clock.Clock
	Sessions *Sessions
	Words    *Words
	Reviews  *Reviews
}

// NewLessons wires the services.
func NewLessons(db store.DB, c clock.Clock, s *srs.Scheduler) *Lessons {
	ses := &Sessions{DB: db, Clock: c}
	return &Lessons{DB: db, Clock: c, Sessions: ses,
		Words:   &Words{DB: db, Clock: c, Sessions: ses},
		Reviews: &Reviews{DB: db, Clock: c, Sessions: ses, Scheduler: s}}
}

// Today is the learner's current local day and time.
type Today struct {
	Date    domain.Date
	Weekday string
	Time    string // 21:40
	Zone    string // IST
}

// Learner is what Claude needs to know about the person.
type Learner struct {
	Name, Level, Goal, NativeLanguage string
	GoalDeadline                      domain.Date // zero if none
	DaysLeft                          int
	Romaji                            bool
	Interests, Quirks                 []string
	TeachingNotes                     string
}

// LastSession is the previous finished lesson.
type LastSession struct {
	Date                domain.Date
	DaysAgo             int
	Summary, NextPlan   string
	GoodSentences       []string
	LongestJPStretchMin float64
	EnglishSwitches     int // -1 if not recorded
}

// ReviewItem is a word to review.
type ReviewItem struct {
	Word, Reading, Meaning, ExampleJA string
	Lapses                            int
	LastResult                        string
	SuggestedMode                     string // production or woven
}

// DueReviews are the words due today, most at risk first.
type DueReviews struct {
	DueTotal int
	Items    []ReviewItem
}

// BundleStats are the learner's totals.
type BundleStats struct {
	WordsTotal, WordsMature, SessionsTotal, MinutesLast7d int
}

// Bundle is everything start_session returns.
type Bundle struct {
	SessionID        uuid.UUID
	Resumed          bool
	Mode             string
	OnboardingNeeded bool
	Today            Today
	Learner          Learner
	Streak           domain.Streak
	LastSession      *LastSession
	Reviews          DueReviews
	FocusMistakes    []FocusMistake
	KnownPatternKeys []string
	Stats            BundleStats
}

// Start opens or resumes a lesson and returns its context bundle. maxReviews, 0 to 30,
// overrides the profile's cap for the mode.
func (l *Lessons) Start(ctx context.Context, userID uuid.UUID, mode string, maxReviews *int) (Bundle, error) {
	if maxReviews != nil && (*maxReviews < 0 || *maxReviews > MaxReviews) {
		return Bundle{}, &domain.KiokuError{Field: "max_reviews", Message: fmt.Sprintf("must be 0 to %d", MaxReviews)}
	}
	started, err := l.Sessions.Start(ctx, userID, mode)
	if err != nil {
		return Bundle{}, err
	}
	b := Bundle{SessionID: started.Session.ID, Resumed: started.Resumed, Mode: started.Session.Mode}
	err = l.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return l.fill(ctx, tx, userID, started.Session, maxReviews, &b)
	})
	if err != nil {
		return Bundle{}, fmt.Errorf("start session: %w", err)
	}
	return b, nil
}

func (l *Lessons) fill(ctx context.Context, tx store.Tx, userID uuid.UUID, ses store.Session, maxReviews *int, b *Bundle) error {
	user, err := tx.LockUser(ctx, userID)
	if err != nil {
		return err
	}
	loc, err := domain.Location(user.Timezone)
	if err != nil {
		return fmt.Errorf("user time zone: %w", err)
	}
	now := l.Clock.Now()
	today := domain.LocalDate(now, loc)
	local := now.In(loc)
	b.Today = Today{Date: today, Weekday: local.Weekday().String()[:3], Time: local.Format("15:04"), Zone: local.Format("MST")}

	p, err := tx.Profile(ctx, user.ID)
	if err != nil {
		return err
	}
	b.OnboardingNeeded = p.Level == "" || p.Goal == ""
	b.Learner = Learner{Name: user.DisplayName, Level: p.Level, Goal: p.Goal, NativeLanguage: p.NativeLanguage,
		GoalDeadline: p.GoalDeadline, Romaji: p.Romaji, Interests: p.Interests, Quirks: p.Quirks, TeachingNotes: p.TeachingNotes}
	if p.GoalDeadline != (domain.Date{}) {
		b.Learner.DaysLeft = p.GoalDeadline.Sub(today)
	}

	days, err := tx.PracticeDays(ctx, user.ID)
	if err != nil {
		return err
	}
	b.Streak = domain.StreakOf(days, today)

	last, notes, err := tx.LastFinishedSession(ctx, user.ID, ses.ID)
	switch {
	case err == nil:
		b.LastSession = &LastSession{Date: last.LocalDate, DaysAgo: today.Sub(last.LocalDate), Summary: notes.Summary,
			NextPlan: notes.NextPlan, GoodSentences: notes.GoodSentences, LongestJPStretchMin: notes.LongestJPStretchMin,
			EnglishSwitches: notes.EnglishSwitches}
	case !errors.Is(err, store.ErrNotFound):
		return err
	}

	limit := p.ReviewCapText
	if ses.Mode == "voice" {
		limit = p.ReviewCapVoice
	}
	if maxReviews != nil {
		limit = *maxReviews
	}
	due, total, err := tx.DueCards(ctx, user.ID, today.AddDays(1).Start(loc), dueCandidates)
	if err != nil {
		return err
	}
	b.Reviews = DueReviews{DueTotal: total, Items: []ReviewItem{}}
	ranked := srs.Rank(due, func(wc store.WordCard) srs.Card { return toSRSCard(wc.Card) }, now, limit)
	ids := make([]uuid.UUID, len(ranked))
	for i, wc := range ranked {
		ids[i] = wc.Card.ID
	}
	results, err := tx.LastResults(ctx, ids)
	if err != nil {
		return err
	}
	for _, wc := range ranked {
		last := results[wc.Card.ID]
		b.Reviews.Items = append(b.Reviews.Items, ReviewItem{Word: wc.Word.SurfaceNorm, Reading: wc.Word.Reading,
			Meaning: wc.Word.Meaning, ExampleJA: wc.Word.ExampleJA, Lapses: int(min(wc.Card.Lapses, 1<<20)), LastResult: last,
			SuggestedMode: srs.SuggestedMode(toSRSCard(wc.Card))})
	}

	if b.FocusMistakes, b.KnownPatternKeys, err = focus(ctx, tx, user.ID); err != nil {
		return err
	}
	st, err := tx.Stats(ctx, user.ID, matureStability, today.AddDays(-6).Start(loc))
	if err != nil {
		return err
	}
	b.Stats = BundleStats{WordsTotal: st.Words, WordsMature: st.MatureWords, SessionsTotal: st.Sessions, MinutesLast7d: st.MinutesSince}
	return nil
}
