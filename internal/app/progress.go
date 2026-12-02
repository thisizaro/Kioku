package app

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
)

// Progress is get_progress's report over the last Days days (ARCHITECTURE 8.11).
type Progress struct {
	From, To                      domain.Date
	DaysPractised, Sessions       int
	Minutes                       int
	Streak                        domain.Streak
	Words                         store.WordTally
	DueToday                      int
	Reviews                       int
	PassRate, HintRate            float64
	Speaking                      []SpeakingWeek
	MistakesActive, MistakesFixed int
	TopMistakes                   []TopMistake
	Course                        *CourseUnit
}

// SpeakingWeek averages the lesson metrics of one 7-day block, oldest first. Nil means no
// lesson in the block reported the metric.
type SpeakingWeek struct {
	WeekStart          domain.Date
	AvgJPStretchMin    *float64
	AvgEnglishSwitches *float64
}

// TopMistake is an open pattern with its error count.
type TopMistake struct {
	Key    string
	Errors int
}

// Progress limits.
const (
	DefaultProgressDays = 30
	minProgressDays     = 7
	maxProgressDays     = 365
	topMistakes         = 5
)

// Progress reports practice, vocabulary, reviews, speaking, mistakes and the course. days 0
// means 30.
func (l *Lessons) Progress(ctx context.Context, userID uuid.UUID, days int) (Progress, error) {
	if days == 0 {
		days = DefaultProgressDays
	}
	if days < minProgressDays || days > maxProgressDays {
		return Progress{}, bad("days", fmt.Sprintf("must be %d to %d", minProgressDays, maxProgressDays))
	}
	var p Progress
	err := l.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return err
		}
		loc, err := domain.Location(user.Timezone)
		if err != nil {
			return fmt.Errorf("user time zone: %w", err)
		}
		today := domain.LocalDate(l.Clock.Now(), loc)
		p.From, p.To = today.AddDays(1-days), today
		since := p.From.Start(loc)

		practice, err := tx.PracticeDays(ctx, user.ID)
		if err != nil {
			return err
		}
		p.Streak = domain.StreakOf(practice, today)
		for _, d := range practice {
			if !d.Before(p.From) && !today.Before(d) {
				p.DaysPractised++
			}
		}
		rows, err := tx.SessionRows(ctx, user.ID, p.From, p.To)
		if err != nil {
			return err
		}
		p.Sessions = len(rows)
		for _, r := range rows {
			p.Minutes += r.Session.Minutes
		}
		p.Speaking = speaking(rows, p.From, p.To)

		if p.Words, err = tx.WordTally(ctx, user.ID, since, matureStability); err != nil {
			return err
		}
		if _, p.DueToday, err = tx.DueCards(ctx, user.ID, today.AddDays(1).Start(loc), 0); err != nil {
			return err
		}
		r, err := tx.ReviewTally(ctx, user.ID, since)
		if err != nil {
			return err
		}
		p.Reviews = r.Count
		if r.Count > 0 {
			p.PassRate = float64(r.Recalled+r.Hinted) / float64(r.Count)
			p.HintRate = float64(r.Hinted) / float64(r.Count)
		}
		if p.MistakesActive, p.MistakesFixed, err = tx.MistakeTally(ctx, user.ID, since); err != nil {
			return err
		}
		top, err := tx.FocusMistakes(ctx, user.ID, topMistakes)
		if err != nil {
			return err
		}
		p.TopMistakes = make([]TopMistake, len(top))
		for i, m := range top {
			p.TopMistakes[i] = TopMistake{Key: m.Key, Errors: m.Errors}
		}
		p.Course, err = courseOf(ctx, tx, user.ID, today)
		return err
	})
	if err != nil {
		return Progress{}, fmt.Errorf("get progress: %w", err)
	}
	return p, nil
}

// speaking splits from..to into 7-day blocks starting at from and averages each block's
// reported metrics. A stretch of 0 and english_switches of -1 mean "not reported".
func speaking(rows []store.SessionRow, from, to domain.Date) []SpeakingWeek {
	var weeks []SpeakingWeek
	for start := from; !to.Before(start); start = start.AddDays(7) {
		weeks = append(weeks, SpeakingWeek{WeekStart: start})
	}
	type sums struct {
		stretch, switches float64
		ns, nw            int
	}
	acc := make([]sums, len(weeks))
	for _, r := range rows {
		i := r.Session.LocalDate.Sub(from) / 7
		if i < 0 || i >= len(acc) {
			continue
		}
		if r.Notes.LongestJPStretchMin > 0 {
			acc[i].stretch += r.Notes.LongestJPStretchMin
			acc[i].ns++
		}
		if r.Notes.EnglishSwitches >= 0 {
			acc[i].switches += float64(r.Notes.EnglishSwitches)
			acc[i].nw++
		}
	}
	for i, a := range acc {
		if a.ns > 0 {
			v := a.stretch / float64(a.ns)
			weeks[i].AvgJPStretchMin = &v
		}
		if a.nw > 0 {
			v := a.switches / float64(a.nw)
			weeks[i].AvgEnglishSwitches = &v
		}
	}
	return weeks
}
