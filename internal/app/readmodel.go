package app

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
)

// Helpers shared by start_session, end_session, get_progress and the dashboard, so the same
// number is computed one way everywhere.

// lastSession is the most recent finished lesson other than except (uuid.Nil for none), or
// nil when there is none.
func lastSession(ctx context.Context, tx store.Tx, userID, except uuid.UUID, today domain.Date) (*LastSession, error) {
	last, notes, err := tx.LastFinishedSession(ctx, userID, except)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &LastSession{Date: last.LocalDate, DaysAgo: today.Sub(last.LocalDate), Summary: notes.Summary,
		NextPlan: notes.NextPlan, GoodSentences: notes.GoodSentences, LongestJPStretchMin: notes.LongestJPStretchMin,
		EnglishSwitches: notes.EnglishSwitches}, nil
}

// lastSaved says when the most recent finished lesson other than except (uuid.Nil for none)
// ended, in the learner's zone, and what it saved. It is nil when there is no such lesson. It
// is what lets the learner trust the memory: "saved at 21:15, 3 words, 5 reviews".
func lastSaved(ctx context.Context, tx store.Tx, userID, except uuid.UUID, loc *time.Location) (*SavedLesson, error) {
	last, _, err := tx.LastFinishedSession(ctx, userID, except)
	if errors.Is(err, store.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	act, err := tx.SessionActivity(ctx, last.ID)
	if err != nil {
		return nil, err
	}
	return &SavedLesson{At: last.EndedAt.In(loc), Words: act.Words, Reviews: act.Reviews, Mistakes: act.Mistakes}, nil
}

// dueBy counts the cards due before the start of the learner's day today+days: days 1 is
// due today, days 2 is due by the end of tomorrow. Overdue cards are included.
func dueBy(ctx context.Context, tx store.Tx, userID uuid.UUID, loc *time.Location, today domain.Date, days int) (int, error) {
	_, total, err := tx.DueCards(ctx, userID, today.AddDays(days).Start(loc), 0)
	return total, err
}

// practiceStreak reads the learner's practice days and the streak they make as of today.
func practiceStreak(ctx context.Context, tx store.Tx, userID uuid.UUID, today domain.Date) (domain.Streak, []domain.Date, error) {
	days, err := tx.PracticeDays(ctx, userID)
	if err != nil {
		return domain.Streak{}, nil, err
	}
	return domain.StreakOf(days, today), days, nil
}

// window is the last days days up to and including today: its first day and the instant it
// starts in the learner's zone.
func window(today domain.Date, days int, loc *time.Location) (from domain.Date, since time.Time) {
	from = today.AddDays(1 - days)
	return from, from.Start(loc)
}
