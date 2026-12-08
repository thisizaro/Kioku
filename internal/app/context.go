package app

import (
	"context"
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
	LastSaved        *SavedLesson // when the last finished lesson was saved and what it saved; nil on a first lesson
	Reviews          DueReviews
	FocusMistakes    []FocusMistake
	KnownPatternKeys []string
	Stats            BundleStats
	Course           *CourseUnit // nil without an unfinished plan
	GradingWarning   string      // set when nearly every recent review was graded "recalled"; empty otherwise
	EvidenceWarning  string      // set when few recent reviews carry the learner's answer; empty otherwise
}

const (
	gradingDays     = 14 // local days, today included
	gradingMin      = 20 // graded reviews needed before the pass rate means anything
	gradingPercent  = 95 // warn when more than this share was recalled without help
	evidencePercent = 50 // warn when fewer than this share of reviews carry an answer
)

// gradingWarning is Claude's cue to grade more strictly. Claude grades its own lessons, so a
// run of "recalled" is a sign of generous grading, and generous grades space words too far.
// Hinted reviews do not count as recalled.
func gradingWarning(t store.ReviewTally) string {
	if t.Count < gradingMin || t.Recalled*100 <= gradingPercent*t.Count {
		return ""
	}
	pct := (t.Recalled*100 + t.Count/2) / t.Count
	return fmt.Sprintf("Grading check: %d%% of reviews in %d days were recalled without help; grade strictly.", pct, gradingDays)
}

// evidenceWarning is Claude's cue to send the learner's answer with every review. A grade with
// no answer behind it cannot be checked later, in the weekly report or by the learner.
func evidenceWarning(t store.ReviewTally) string {
	if t.Count < gradingMin || t.Answered*100 >= evidencePercent*t.Count {
		return ""
	}
	pct := t.Answered * 100 / t.Count
	return fmt.Sprintf("Evidence check: only %d%% of reviews in %d days included the learner's answer; send answer with every review.", pct, gradingDays)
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
	b.OnboardingNeeded = onboardingNeeded(p)
	b.Learner = learnerOf(user, p, today)

	if b.Streak, _, err = practiceStreak(ctx, tx, user.ID, today); err != nil {
		return err
	}
	if b.Course, err = courseOf(ctx, tx, user.ID, today); err != nil {
		return err
	}

	if b.LastSession, err = lastSession(ctx, tx, user.ID, ses.ID, today); err != nil {
		return err
	}
	if b.LastSaved, err = lastSaved(ctx, tx, user.ID, ses.ID, loc); err != nil {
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
	_, since := window(today, gradingDays, loc)
	tally, err := tx.ReviewTally(ctx, user.ID, since)
	if err != nil {
		return err
	}
	b.GradingWarning = gradingWarning(tally)
	b.EvidenceWarning = evidenceWarning(tally)
	b.Stats = BundleStats{WordsTotal: st.Words, WordsMature: st.MatureWords, SessionsTotal: st.Sessions, MinutesLast7d: st.MinutesSince}
	return nil
}
