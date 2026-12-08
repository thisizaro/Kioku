package app

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
)

// UserReport is one learner's counts over a window, for `kioku report`. It holds counts, plus a
// few of the learner's graded answers (DEC-0048) so the grades can be checked; no summaries or
// other lesson text.
type UserReport struct {
	User         store.User
	From, To     domain.Date // the window, today included
	Finished     int         // lessons finished in the window
	Saved        int         // of those, saved by end_session
	AutoClosed   int         // of those, closed by the server after the learner went quiet
	Minutes      int
	WordsAdded   int
	Reviews      int
	Answered     int // of those, how many kept the learner's answer
	OpenMistakes int
	Answers      []ReportAnswer // spread across lessons, up to maxReportAnswers; see sampleAnswers
}

// maxReportAnswers is how many graded answers the report shows to check against the grades.
// answerPool is how many of the newest answered reviews the sample is picked from.
const (
	maxReportAnswers = 5
	answerPool       = 500
)

// ReportAnswer is a review with the learner's answer, so the learner can check the grade.
type ReportAnswer struct{ Word, Answer, Result string }

// WeeklyReport counts, for every learner, the last days days up to and including today in the
// learner's own time zone, in one transaction.
func WeeklyReport(ctx context.Context, db store.DB, now time.Time, days int) ([]UserReport, error) {
	var out []UserReport
	err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		e, err := store.AsExporter(tx)
		if err != nil {
			return err
		}
		users, err := e.AllUsers(ctx)
		if err != nil {
			return err
		}
		for _, u := range users {
			r, err := reportUser(ctx, tx, u, now, days)
			if err != nil {
				return fmt.Errorf("user %s: %w", u.ID, err)
			}
			out = append(out, r)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("weekly report: %w", err)
	}
	return out, nil
}

func reportUser(ctx context.Context, tx store.Tx, u store.User, now time.Time, days int) (UserReport, error) {
	loc, err := domain.Location(u.Timezone)
	if err != nil {
		return UserReport{}, err
	}
	today := domain.LocalDate(now, loc)
	r := UserReport{User: u, To: today}
	var since time.Time
	r.From, since = window(today, days, loc)
	rows, err := tx.SessionRows(ctx, u.ID, r.From, r.To)
	if err != nil {
		return UserReport{}, err
	}
	r.Finished = len(rows)
	for _, row := range rows {
		if row.Session.Status == store.SessionClosed {
			r.Saved++
		} else {
			r.AutoClosed++
		}
		r.Minutes += row.Session.Minutes
	}
	reviews, err := tx.ReviewTally(ctx, u.ID, since)
	if err != nil {
		return UserReport{}, err
	}
	r.Reviews, r.Answered = reviews.Count, reviews.Answered
	words, err := tx.WordTally(ctx, u.ID, since, 0)
	if err != nil {
		return UserReport{}, err
	}
	r.WordsAdded = words.AddedSince
	if r.OpenMistakes, _, err = tx.MistakeTally(ctx, u.ID, since); err != nil {
		return UserReport{}, err
	}
	answered, err := tx.AnsweredReviews(ctx, u.ID, since, answerPool)
	if err != nil {
		return UserReport{}, err
	}
	for _, a := range sampleAnswers(answered, maxReportAnswers) {
		r.Answers = append(r.Answers, ReportAnswer{Word: a.Word, Answer: a.Answer, Result: a.Result})
	}
	return r, nil
}

// sampleAnswers picks up to n reviews from newest-first input so that one long lesson cannot
// fill the sample: the newest review of each lesson first (newest lessons first), then the
// newest of the rest. It is deterministic for a given input.
func sampleAnswers(newestFirst []store.AnsweredReview, n int) []store.AnsweredReview {
	var out, rest []store.AnsweredReview
	seen := map[uuid.UUID]bool{}
	for _, a := range newestFirst {
		if len(out) < n && !seen[a.SessionID] {
			seen[a.SessionID] = true
			out = append(out, a)
		} else {
			rest = append(rest, a)
		}
	}
	return append(out, rest[:min(n-len(out), len(rest))]...)
}
