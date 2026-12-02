package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

func planSuite(t *testing.T, open func(*testing.T) store.DB) {
	for name, f := range map[string]func(*testing.T, store.DB){
		"set and show":      planSetAndShow,
		"replace":           planReplace,
		"rejects":           planRejects,
		"complete a unit":   planComplete,
		"pace":              planPace,
		"words link a unit": planWords,
	} {
		t.Run(name, func(t *testing.T) { f(t, open(t)) })
	}
}

func TestPlan(t *testing.T) { planSuite(t, func(*testing.T) store.DB { return memstore.New() }) }

// twelveWeeks is the tutor's default plan (ARCHITECTURE 9.9).
func twelveWeeks() PlanInput {
	in := PlanInput{Title: "Basic conversation in 3 months", Goal: "basic conversation"}
	for w := 1; w <= 12; w++ {
		in.Units = append(in.Units, UnitInput{Week: w, Situation: fmt.Sprintf("situation %d", w), GrammarPoints: []string{"は", "です"},
			CanDo: "I can introduce myself.", Checkpoint: "A 5-minute self-introduction."})
	}
	return in
}

func setPlan(t *testing.T, l *Lessons, u store.User, in PlanInput) PlanSaved {
	t.Helper()
	got, err := l.SetCoursePlan(context.Background(), u.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func planSetAndShow(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	b, _ := l.Start(context.Background(), u.ID, "text", nil)
	if b.Course != nil {
		t.Fatalf("course before a plan: %+v", b.Course)
	}
	got := setPlan(t, l, u, twelveWeeks())
	if got.TotalWeeks != 12 || got.CurrentWeek != 1 || got.StartDate.String() != "2026-12-09" || got.EndDate.String() != "2027-03-02" {
		t.Errorf("%+v", got)
	}
	b, err := l.Start(context.Background(), u.ID, "text", nil)
	if err != nil || b.Course == nil {
		t.Fatalf("%+v %v", b.Course, err)
	}
	c := *b.Course
	if c.Week != 1 || c.TotalWeeks != 12 || c.Situation != "situation 1" || c.WordsTarget != 20 || c.Pace != "on_track" ||
		len(c.GrammarPoints) != 2 || c.CanDo == "" || c.Checkpoint == "" {
		t.Errorf("%+v", c)
	}
}

func planReplace(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	setPlan(t, l, u, twelveWeeks())
	short := PlanInput{Title: "Two weeks", Goal: "ordering food", StartDate: "2026-12-14",
		Units: []UnitInput{{Week: 1, Situation: "cafe", CanDo: "order", Checkpoint: "order a coffee", TargetWords: 10}, {Week: 2, Situation: "shop", CanDo: "buy", Checkpoint: "buy"}}}
	_, err := l.SetCoursePlan(context.Background(), u.ID, short)
	var k *domain.KiokuError
	if !errors.As(err, &k) || !strings.Contains(k.Message, "replace_existing") {
		t.Fatalf("replacing without asking: %v", err)
	}
	short.ReplaceExisting = true
	got := setPlan(t, l, u, short)
	if got.TotalWeeks != 2 || got.StartDate.String() != "2026-12-14" || got.EndDate.String() != "2026-12-27" {
		t.Errorf("%+v", got)
	}
	b, _ := l.Start(context.Background(), u.ID, "text", nil)
	if b.Course == nil || b.Course.Situation != "cafe" || b.Course.WordsTarget != 10 || b.Course.TotalWeeks != 2 {
		t.Errorf("%+v", b.Course)
	}
}

func planRejects(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	long := twelveWeeks()
	for len(long.Units) < 53 {
		long.Units = append(long.Units, UnitInput{Week: len(long.Units) + 1, Situation: "s", CanDo: "c", Checkpoint: "k"})
	}
	for name, f := range map[string]func(*PlanInput){
		"no title":      func(p *PlanInput) { p.Title = " " },
		"no units":      func(p *PlanInput) { p.Units = nil },
		"53 units":      func(p *PlanInput) { *p = long },
		"week gap":      func(p *PlanInput) { p.Units[3].Week = 30 },
		"week repeated": func(p *PlanInput) { p.Units[1].Week = 1 },
		"5 grammar":     func(p *PlanInput) { p.Units[0].GrammarPoints = []string{"a", "b", "c", "d", "e"} },
		"4 words":       func(p *PlanInput) { p.Units[0].TargetWords = 4 },
		"51 words":      func(p *PlanInput) { p.Units[0].TargetWords = 51 },
		"no situation":  func(p *PlanInput) { p.Units[0].Situation = "" },
		"no checkpoint": func(p *PlanInput) { p.Units[0].Checkpoint = "" },
		"bad start":     func(p *PlanInput) { p.StartDate = "next Monday" },
		"NUL":           func(p *PlanInput) { p.Units[0].CanDo = "a\x00" },
	} {
		in := twelveWeeks()
		f(&in)
		_, err := l.SetCoursePlan(context.Background(), u.ID, in)
		var k *domain.KiokuError
		if !errors.As(err, &k) {
			t.Errorf("%s: %v", name, err)
		}
	}
	b, _ := l.Start(context.Background(), u.ID, "text", nil)
	if b.Course != nil {
		t.Errorf("a rejected plan was saved: %+v", b.Course)
	}
}

func planComplete(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	in := twelveWeeks()
	in.Units = in.Units[:2]
	setPlan(t, l, u, in)
	if _, err := l.Start(context.Background(), u.ID, "text", nil); err != nil {
		t.Fatal(err)
	}
	clk.add(30 * time.Minute)
	end := lessonInput("")
	end.UnitCompleted = true
	got, err := l.End(context.Background(), u.ID, end)
	if err != nil || got.Course == nil || !got.Course.UnitCompleted || got.Course.NextUnit == nil || got.Course.NextUnit.Week != 2 {
		t.Fatalf("%+v %v", got.Course, err)
	}
	// A retry of the same end_session must not complete week 2 as well.
	again, err := l.End(context.Background(), u.ID, end)
	if err != nil || again.Course == nil || again.Course.NextUnit == nil || again.Course.NextUnit.Week != 2 {
		t.Fatalf("retry: %+v %v", again.Course, err)
	}
	b, _ := l.Start(context.Background(), u.ID, "text", nil)
	if b.Course == nil || b.Course.Week != 2 {
		t.Fatalf("after week 1: %+v", b.Course)
	}
	clk.add(30 * time.Minute)
	got, err = l.End(context.Background(), u.ID, end)
	if err != nil || got.Course == nil || !got.Course.UnitCompleted || got.Course.NextUnit != nil {
		t.Fatalf("last unit: %+v %v", got.Course, err)
	}
	if b, _ := l.Start(context.Background(), u.ID, "text", nil); b.Course != nil {
		t.Errorf("a finished plan still shows a unit: %+v", b.Course)
	}
	clk.add(30 * time.Minute)
	if _, err := l.End(context.Background(), u.ID, end); err == nil {
		t.Error("unit_completed with no unit left was accepted")
	}
	plain := lessonInput("")
	if got, err := l.End(context.Background(), u.ID, plain); err != nil || got.Course != nil {
		t.Errorf("without unit_completed: %+v %v", got.Course, err)
	}
}

func planPace(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	in := twelveWeeks()
	in.StartDate = "2026-11-25" // two weeks before today
	setPlan(t, l, u, in)
	b, _ := l.Start(context.Background(), u.ID, "text", nil)
	if b.Course == nil || b.Course.Pace != "behind" || b.Course.WeeksBehind != 2 {
		t.Errorf("%+v", b.Course)
	}
	clk.add(time.Hour)
}

func planWords(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	setPlan(t, l, u, twelveWeeks())
	clk.add(time.Minute)
	if _, err := l.Words.Add(context.Background(), u.ID, "", []WordInput{{Word: "名前", Reading: "なまえ", Meaning: "name"}, {Word: "探す", Reading: "さがす", Meaning: "to look for"}}); err != nil {
		t.Fatal(err)
	}
	b, _ := l.Start(context.Background(), u.ID, "text", nil)
	if b.Course == nil || b.Course.WordsAdded != 1 { // 探す was learned before the plan
		t.Errorf("%+v", b.Course)
	}
}
