package app

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
)

// UnitInput is one week of a course plan written by Claude (ARCHITECTURE 8.10).
type UnitInput struct {
	Week          int
	Situation     string
	GrammarPoints []string
	TargetWords   int // 0 means the default, 20
	CanDo         string
	Checkpoint    string
}

// PlanInput is set_course_plan's input.
type PlanInput struct {
	Title, Goal     string
	StartDate       string // YYYY-MM-DD; empty means today
	ReplaceExisting bool
	Units           []UnitInput
}

// PlanSaved describes the plan that was saved.
type PlanSaved struct {
	Title                   string
	TotalWeeks, CurrentWeek int
	StartDate, EndDate      domain.Date
}

// CourseUnit is the current unit as start_session and get_progress show it.
type CourseUnit struct {
	Week, TotalWeeks        int
	Situation               string
	GrammarPoints           []string
	CanDo, Checkpoint       string
	WordsAdded, WordsTarget int
	Pace                    string
	WeeksBehind             int
}

// NextUnit names the unit that became current.
type NextUnit struct {
	Week      int
	Situation string
}

// CourseEnded is what end_session reports about the course.
type CourseEnded struct {
	UnitCompleted bool
	NextUnit      *NextUnit // nil when the plan is finished
}

// Plan limits (ARCHITECTURE 8.10; the text lengths are DEC-0043).
const (
	MaxUnits         = 52
	maxGrammarPoints = 4
	defaultTarget    = 20
	minTarget        = 5
	maxTarget        = 50
	maxPlanTitle     = 120
	maxPlanGoal      = 200
	maxUnitText      = 300
	maxStartOffset   = 365 // days before or after today
)

func (in PlanInput) check() error {
	if err := firstErr(textField("title", &in.Title, 1, maxPlanTitle), textField("goal", &in.Goal, 0, maxPlanGoal)); err != nil {
		return err
	}
	if in.StartDate != "" {
		if _, err := domain.ParseDate(in.StartDate); err != nil {
			return bad("start_date", "must look like 2027-01-04")
		}
	}
	if len(in.Units) < 1 || len(in.Units) > MaxUnits {
		return bad("units", fmt.Sprintf("must have 1 to %d units", MaxUnits))
	}
	weeks := make([]int, len(in.Units))
	for i, u := range in.Units {
		weeks[i] = u.Week
		f := func(name string) string { return fmt.Sprintf("units[%d].%s", i, name) }
		if len(u.GrammarPoints) > maxGrammarPoints {
			return bad(f("grammar_points"), fmt.Sprintf("must have at most %d items", maxGrammarPoints))
		}
		if u.TargetWords != 0 && (u.TargetWords < minTarget || u.TargetWords > maxTarget) {
			return bad(f("target_words"), fmt.Sprintf("must be %d to %d", minTarget, maxTarget))
		}
		if err := firstErr(textField(f("situation"), &u.Situation, 1, maxUnitText), textField(f("can_do"), &u.CanDo, 1, maxUnitText),
			textField(f("checkpoint"), &u.Checkpoint, 1, maxUnitText), listField(f("grammar_points"), u.GrammarPoints, maxUnitText)); err != nil {
			return err
		}
	}
	slices.Sort(weeks)
	for i, w := range weeks {
		if w != i+1 {
			return bad("units", "weeks must be numbered 1, 2, 3 and so on, each once")
		}
	}
	return nil
}

// SetCoursePlan saves a plan with week 1 current. An active plan is replaced only when
// ReplaceExisting is set, so Claude has to confirm with the learner first.
func (l *Lessons) SetCoursePlan(ctx context.Context, userID uuid.UUID, in PlanInput) (PlanSaved, error) {
	if err := in.check(); err != nil {
		return PlanSaved{}, err
	}
	var out PlanSaved
	err := l.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return err
		}
		loc, err := domain.Location(user.Timezone)
		if err != nil {
			return fmt.Errorf("user time zone: %w", err)
		}
		now := l.Clock.Now()
		start := domain.LocalDate(now, loc)
		if in.StartDate != "" {
			start, _ = domain.ParseDate(in.StartDate) // checked above
			today := domain.LocalDate(now, loc)
			if start.Before(today.AddDays(-maxStartOffset)) || today.AddDays(maxStartOffset).Before(start) {
				return bad("start_date", fmt.Sprintf("must be within %d days of today (%s)", maxStartOffset, today))
			}
		}
		old, oldUnits, err := tx.ActivePlan(ctx, user.ID)
		switch {
		case err == nil && !in.ReplaceExisting:
			return bad("replace_existing", fmt.Sprintf("the learner already follows %q (%s); you must confirm with them "+
				"that it should be replaced, then call again with replace_existing true", old.Title, plural(len(oldUnits), "week")))
		case err == nil:
			if err := tx.ArchivePlan(ctx, user.ID, old.ID); err != nil {
				return err
			}
		case !errors.Is(err, store.ErrNotFound):
			return err
		}
		p := store.Plan{ID: uuid.New(), UserID: user.ID, Title: strings.TrimSpace(in.Title), Goal: strings.TrimSpace(in.Goal),
			StartDate: start, Status: "active", CreatedAt: now}
		units := make([]store.Unit, len(in.Units))
		for i, u := range in.Units {
			status, target := "upcoming", u.TargetWords
			if u.Week == 1 {
				status = "current"
			}
			if target == 0 {
				target = defaultTarget
			}
			points := make([]string, len(u.GrammarPoints))
			for j, g := range u.GrammarPoints {
				points[j] = strings.TrimSpace(g)
			}
			units[i] = store.Unit{ID: uuid.New(), PlanID: p.ID, Week: u.Week, Situation: strings.TrimSpace(u.Situation),
				GrammarPoints: points, TargetWords: target, CanDo: strings.TrimSpace(u.CanDo),
				Checkpoint: strings.TrimSpace(u.Checkpoint), Status: status}
		}
		if err := tx.CreatePlan(ctx, p, units); err != nil {
			return err
		}
		out = PlanSaved{Title: p.Title, TotalWeeks: len(units), CurrentWeek: 1, StartDate: start,
			EndDate: start.AddDays(7*len(units) - 1)}
		return nil
	})
	if err != nil {
		return PlanSaved{}, fmt.Errorf("set course plan: %w", err)
	}
	return out, nil
}

// activeUnit loads the active plan and the index of its current unit (-1 when finished).
// It returns store.ErrNotFound when the learner has no active plan.
func activeUnit(ctx context.Context, tx store.Tx, userID uuid.UUID) (store.Plan, []store.Unit, int, error) {
	p, units, err := tx.ActivePlan(ctx, userID)
	if err != nil {
		return store.Plan{}, nil, -1, err
	}
	statuses := make([]string, len(units))
	for i, u := range units {
		statuses[i] = u.Status
	}
	return p, units, domain.CurrentUnit(statuses), nil
}

// currentUnitID is the unit that new sessions and words belong to, or uuid.Nil.
func currentUnitID(ctx context.Context, tx store.Tx, userID uuid.UUID) (uuid.UUID, error) {
	_, units, i, err := activeUnit(ctx, tx, userID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && i < 0) {
		return uuid.Nil, nil
	}
	if err != nil {
		return uuid.Nil, err
	}
	return units[i].ID, nil
}

// courseOf is the current unit with its progress, or nil without an unfinished plan.
func courseOf(ctx context.Context, tx store.Tx, userID uuid.UUID, today domain.Date) (*CourseUnit, error) {
	p, units, i, err := activeUnit(ctx, tx, userID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && i < 0) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	u := units[i]
	added, err := tx.UnitWords(ctx, u.ID)
	if err != nil {
		return nil, err
	}
	pace, behind := domain.Pace(u.Week, p.StartDate, today)
	return &CourseUnit{Week: u.Week, TotalWeeks: len(units), Situation: u.Situation, GrammarPoints: u.GrammarPoints,
		CanDo: u.CanDo, Checkpoint: u.Checkpoint, WordsAdded: added, WordsTarget: u.TargetWords, Pace: pace, WeeksBehind: behind}, nil
}

// completeUnit marks the current unit done and the next one current. A lesson completes at
// most one unit, so a retried end_session does not skip a week (DEC-0043).
func (l *Lessons) completeUnit(ctx context.Context, tx store.Tx, userID uuid.UUID, ses store.Session) (*CourseEnded, error) {
	p, units, i, err := activeUnit(ctx, tx, userID)
	if errors.Is(err, store.ErrNotFound) {
		return nil, bad("unit_completed", "the learner has no course plan; leave unit_completed out")
	}
	if err != nil {
		return nil, err
	}
	if ses.Status == store.SessionClosed && p.CreatedAt.After(ses.EndedAt) {
		// A retry after the plan was replaced: the checkpoint passed belongs to the plan that
		// was active when the lesson ended, so nothing in this plan is completed.
		out := &CourseEnded{}
		if i >= 0 {
			out.NextUnit = &NextUnit{Week: units[i].Week, Situation: units[i].Situation}
		}
		return out, nil
	}
	next := func(i int) *CourseEnded {
		out := &CourseEnded{UnitCompleted: true}
		if i >= 0 && i < len(units) {
			out.NextUnit = &NextUnit{Week: units[i].Week, Situation: units[i].Situation}
		}
		return out
	}
	for _, u := range units {
		if u.Status == "done" && u.CompletedAt.After(ses.StartedAt) {
			return next(i), nil // this lesson already completed a unit
		}
	}
	if i < 0 {
		return nil, bad("unit_completed", "every unit of the plan is already done; leave unit_completed out")
	}
	now := l.Clock.Now()
	if err := tx.SetUnitStatus(ctx, units[i].ID, "done", now); err != nil {
		return nil, err
	}
	if i+1 < len(units) {
		if err := tx.SetUnitStatus(ctx, units[i+1].ID, "current", units[i+1].CompletedAt); err != nil {
			return nil, err
		}
	}
	return next(i + 1), nil
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
