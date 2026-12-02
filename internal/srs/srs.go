// Package srs schedules reviews with FSRS. Reviews happen in conversation about once a day,
// so intervals are whole days: no same-day learning steps, retention 0.9, at most a year.
package srs

import (
	"cmp"
	"fmt"
	"slices"
	"time"

	fsrs "github.com/open-spaced-repetition/go-fsrs/v4"

	"github.com/thisizaro/kioku/internal/domain"
)

// MaxIntervalDays is the longest gap between two reviews.
const MaxIntervalDays = 365

// matureStability marks a word known well enough to be woven into conversation.
const matureStability = 21

// ranker computes retrievability the library's way, in whole elapsed days, as ARCHITECTURE 9.2
// specifies; the weights are the same for every scheduler.
var ranker = fsrs.NewFSRS(fsrs.DefaultParam())

// State is a card's learning stage: new, learning, review or relearning.
type State = fsrs.State

// Card is the scheduling state of one word.
type Card = fsrs.Card

// Scheduler applies FSRS.
type Scheduler struct{ f *fsrs.FSRS }

// NewScheduler returns the scheduler Kioku uses. Fuzz spreads reviews so they do not bunch
// on one day.
func NewScheduler() *Scheduler { return newScheduler(true) }

func newScheduler(fuzz bool) *Scheduler {
	p := fsrs.DefaultParam()
	p.RequestRetention = 0.9
	p.MaximumInterval = MaxIntervalDays
	p.EnableFuzz = fuzz
	p.EnableShortTerm = false
	p.LearningSteps = nil
	p.RelearningSteps = nil
	return &Scheduler{fsrs.NewFSRS(p)}
}

// RatingFor maps Claude's three grades to FSRS ratings. Easy is never used: near-binary
// grading by a model is more consistent (DEC-0007).
func RatingFor(result string) (fsrs.Rating, error) {
	switch result {
	case "recalled":
		return fsrs.Good, nil
	case "recalled_with_hint":
		return fsrs.Hard, nil
	case "failed":
		return fsrs.Again, nil
	}
	return 0, &domain.KiokuError{Field: "result", Message: "must be recalled, recalled_with_hint or failed"}
}

// NewCard is a word introduced on day today: first due at the start of tomorrow, so a word is
// never reviewed on the day it was taught.
func NewCard(today domain.Date, loc *time.Location) Card {
	return fsrs.NewCard(today.AddDays(1).Start(loc).UTC())
}

// Review applies one graded review at now. go-fsrs counts elapsed days by UTC date; the
// times are shifted to the learner's wall clock around the call so days are the learner's
// (DEC-0028). A review timed before the previous one, from clock skew, counts as simultaneous.
func (s *Scheduler) Review(c Card, now time.Time, result string, loc *time.Location) (Card, fsrs.ReviewLog, error) {
	rating, err := RatingFor(result)
	if err != nil {
		return Card{}, fsrs.ReviewLog{}, err
	}
	if !c.LastReview.IsZero() && now.Before(c.LastReview) {
		now = c.LastReview
	}
	local := c
	local.Due, local.LastReview = toWall(c.Due, loc), toWall(c.LastReview, loc)
	wallNow := toWall(now, loc)
	// When clocks fall back, a later instant can read as an earlier wall time.
	if wallNow.Before(local.LastReview) {
		wallNow = local.LastReview
	}
	info, err := s.f.Next(local, wallNow, rating)
	if err != nil {
		return Card{}, fsrs.ReviewLog{}, fmt.Errorf("schedule review: %w", err)
	}
	next, log := info.Card, info.ReviewLog
	// go-fsrs keeps Good at least a day above Hard after capping both, so near the cap it can
	// record 366 days while the due date is already capped at 365.
	if next.ScheduledDays > MaxIntervalDays {
		next.ScheduledDays = MaxIntervalDays
		next.Due = next.LastReview.AddDate(0, 0, MaxIntervalDays)
	}
	next.Due, log.Due = fromWall(next.Due, loc), fromWall(log.Due, loc)
	// The real instant, which a repeated hour at a clock change would make ambiguous.
	next.LastReview, log.Review = now, now
	return next, log, nil
}

// toWall expresses t's local wall-clock reading as if it were UTC.
func toWall(t time.Time, loc *time.Location) time.Time {
	if t.IsZero() {
		return t
	}
	l := t.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), l.Hour(), l.Minute(), l.Second(), l.Nanosecond(), time.UTC)
}

// fromWall reverses toWall, returning UTC. A wall time that does not exist, because clocks
// jumped forward at midnight, is moved to the start of its day rather than into the day before.
func fromWall(t time.Time, loc *time.Location) time.Time {
	if t.IsZero() {
		return t
	}
	out := time.Date(t.Year(), t.Month(), t.Day(), t.Hour(), t.Minute(), t.Second(), t.Nanosecond(), loc)
	if day := domain.LocalDate(t, time.UTC); domain.LocalDate(out, loc).Before(day) {
		out = day.Start(loc)
	}
	return out.UTC()
}

// IntervalDays is the number of the learner's calendar days from the last review to the due
// date. It is what Claude is told as interval_days.
func IntervalDays(c Card, loc *time.Location) int {
	if c.LastReview.IsZero() {
		return 0
	}
	return domain.LocalDate(c.Due, loc).Sub(domain.LocalDate(c.LastReview, loc))
}

// DueBy reports whether the card is due by the end of the learner's day at now.
func DueBy(c Card, now time.Time, loc *time.Location) bool {
	return c.Due.Before(domain.LocalDate(now, loc).AddDays(1).Start(loc))
}

// Retrievability is the chance, from 0 to 1, that the learner still recalls the word. A card
// never reviewed has 0.
func Retrievability(c Card, now time.Time) float64 {
	if c.State == fsrs.New || c.LastReview.IsZero() {
		return 0
	}
	if now.Before(c.LastReview) {
		return 1 // clock skew: as good as just reviewed
	}
	r, err := ranker.Retrievability(c, now)
	if err != nil {
		return 0 // a card the library cannot read is treated as most at risk
	}
	return r
}

// Rank orders items most at risk first (lowest retrievability, then more lapses, then
// earliest due) and keeps at most limit. New words have retrievability 0, so they come first:
// learning them is the point of reviewing them tomorrow (ARCHITECTURE 9.2).
func Rank[T any](items []T, card func(T) Card, now time.Time, limit int) []T {
	type scored struct {
		item T
		r    float64
		c    Card
	}
	s := make([]scored, len(items))
	for i, it := range items {
		c := card(it)
		s[i] = scored{it, Retrievability(c, now), c}
	}
	slices.SortStableFunc(s, func(a, b scored) int {
		return cmp.Or(cmp.Compare(a.r, b.r), cmp.Compare(b.c.Lapses, a.c.Lapses), a.c.Due.Compare(b.c.Due))
	})
	limit = min(max(limit, 0), len(s))
	out := make([]T, 0, limit)
	for _, x := range s[:limit] {
		out = append(out, x.item)
	}
	return out
}

// SuggestedMode is "woven" for a mature word, to use in conversation rather than quiz.
func SuggestedMode(c Card) string {
	if c.State == fsrs.Review && c.Stability >= matureStability {
		return "woven"
	}
	return "production"
}
