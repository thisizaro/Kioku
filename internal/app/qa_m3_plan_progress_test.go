package app

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/srs"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

// qaM3Suite covers the M3 QA cases (ARCHITECTURE 8.10, 8.11, 9.8, 16.3) against any store.
func qaM3Suite(t *testing.T, open func(*testing.T) store.DB) {
	for name, f := range map[string]func(*testing.T, store.DB){
		"progress range bounds at IST midnight": qaProgressISTBounds,
		"progress follows a time zone change":   qaProgressTimezoneChange,
		"progress days limits and blocks":       qaProgressDays,
		"plan default start at IST midnight":    qaPlanStartAtMidnight,
		"pace turns at IST midnight":            qaPaceAtMidnight,
		"plan input limits":                     qaPlanLimits,
		"plans are per learner":                 qaPlanCrossUser,
		"unit_completed error rolls back":       qaUnitCompletedRollsBack,
		"plan replaced mid-lesson":              qaPlanReplacedMidLesson,
		"concurrent set_course_plan":            qaConcurrentSetPlan,
		"unit_completed added to a retry":       qaUnitCompletedOnRetry,
	} {
		t.Run(name, func(t *testing.T) { f(t, open(t)) })
	}
}

func TestQAM3PlanProgress(t *testing.T) {
	qaM3Suite(t, func(*testing.T) store.DB { return memstore.New() })
}

// freshLearner is a learner in Asia/Kolkata with nothing saved.
func freshLearner(t *testing.T, db store.DB) (*Lessons, *clockAt, store.User) {
	t.Helper()
	u := storetest.NewUser("qa")
	if err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		return tx.CreateProfile(ctx, u.ID)
	}); err != nil {
		t.Fatal(err)
	}
	clk := &clockAt{}
	clk.set("2026-12-01T12:00:00")
	return NewLessons(db, clk, srs.NewScheduler()), clk, u
}

func must[T any](t *testing.T) func(T, error) T {
	return func(v T, err error) T {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
}

func kerr(err error) *domain.KiokuError {
	var k *domain.KiokuError
	if errors.As(err, &k) {
		return k
	}
	return nil
}

func qaProgressISTBounds(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := freshLearner(t, db)
	// Two words learned on 2026-12-01, outside every range below.
	must[Added](t)(l.Words.Add(ctx, u.ID, "", []WordInput{{Word: "名前", Reading: "なまえ", Meaning: "name"}, {Word: "理由", Reading: "りゆう", Meaning: "reason"}}))
	must[store.Session](t)(l.Sessions.End(ctx, u.ID, "", nil))
	// Lesson 1 on 2026-12-02, its last minute before IST midnight.
	clk.set("2026-12-02T23:50:00")
	must[Started](t)(l.Sessions.Start(ctx, u.ID, "text"))
	clk.set("2026-12-02T23:59:00")
	must[Added](t)(l.Words.Add(ctx, u.ID, "", []WordInput{{Word: "猫", Reading: "ねこ", Meaning: "cat"}}))
	must[Recorded](t)(l.Reviews.Record(ctx, u.ID, "", []ReviewInput{{Word: "名前", Result: "recalled"}}))
	clk.set("2026-12-02T23:59:59")
	must[store.Session](t)(l.Sessions.End(ctx, u.ID, "", nil))
	// Lesson 2 at exactly IST midnight, 2026-12-03 00:00 (18:30 UTC on 12-02).
	clk.set("2026-12-03T00:00:00")
	must[Started](t)(l.Sessions.Start(ctx, u.ID, "text"))
	must[Added](t)(l.Words.Add(ctx, u.ID, "", []WordInput{{Word: "犬", Reading: "いぬ", Meaning: "dog"}}))
	must[Recorded](t)(l.Reviews.Record(ctx, u.ID, "", []ReviewInput{{Word: "理由", Result: "recalled_with_hint"}}))
	clk.set("2026-12-03T00:20:00")
	must[store.Session](t)(l.Sessions.End(ctx, u.ID, "", nil))

	for _, c := range []struct {
		now             string
		days            int
		from, to        string
		sessions, added int
		reviews         int
		pass, hint      float64
	}{
		{"2026-12-09T12:00:00", 7, "2026-12-03", "2026-12-09", 1, 1, 1, 1, 1},
		{"2026-12-09T23:59:59", 7, "2026-12-03", "2026-12-09", 1, 1, 1, 1, 1},
		{"2026-12-10T00:00:00", 7, "2026-12-04", "2026-12-10", 0, 0, 0, 0, 0},
		{"2026-12-09T12:00:00", 0, "2026-11-10", "2026-12-09", 3, 4, 2, 1, 0.5},
		{"2026-12-09T12:00:00", 8, "2026-12-02", "2026-12-09", 2, 2, 2, 1, 0.5},
	} {
		clk.set(c.now)
		p, err := l.Progress(ctx, u.ID, c.days)
		if err != nil {
			t.Fatal(err)
		}
		if p.From.String() != c.from || p.To.String() != c.to {
			t.Errorf("%s/%d: range %s..%s, want %s..%s", c.now, c.days, p.From, p.To, c.from, c.to)
		}
		if p.Sessions != c.sessions || p.Words.AddedSince != c.added || p.Reviews != c.reviews || p.PassRate != c.pass || p.HintRate != c.hint {
			t.Errorf("%s/%d: sessions %d added %d reviews %d pass %v hint %v; want %d %d %d %v %v", c.now, c.days,
				p.Sessions, p.Words.AddedSince, p.Reviews, p.PassRate, p.HintRate, c.sessions, c.added, c.reviews, c.pass, c.hint)
		}
		if p.Words.Total != 4 {
			t.Errorf("%s: total %d", c.now, p.Words.Total)
		}
		if p.Minutes < 0 || (p.Sessions == 0 && p.Minutes != 0) {
			t.Errorf("%s: minutes %d with %d sessions", c.now, p.Minutes, p.Sessions)
		}
	}
}

func qaProgressTimezoneChange(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := freshLearner(t, db)
	clk.set("2026-12-09T08:00:00") // 2026-12-08 18:30 in Los Angeles
	if p := must[Progress](t)(l.Progress(ctx, u.ID, 7)); p.To.String() != "2026-12-09" {
		t.Fatalf("IST today %s", p.To)
	}
	if _, err := l.UpdateProfile(ctx, u.ID, ProfilePatch{Timezone: str("America/Los_Angeles")}); err != nil {
		t.Fatal(err)
	}
	p := must[Progress](t)(l.Progress(ctx, u.ID, 7))
	if p.To.String() != "2026-12-08" || p.From.String() != "2026-12-02" {
		t.Errorf("after moving to Los Angeles: %s..%s", p.From, p.To)
	}
	if p.Course != nil || p.Reviews != 0 || p.PassRate != 0 || len(p.TopMistakes) != 0 || p.Streak.Current != 0 {
		t.Errorf("empty learner report: %+v", p)
	}
}

func qaProgressDays(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, _, u := freshLearner(t, db)
	for _, c := range []struct {
		days, blocks int
		ok           bool
	}{
		{-1, 0, false}, {6, 0, false}, {366, 0, false}, {1 << 30, 0, false},
		{0, 5, true}, {7, 1, true}, {8, 2, true}, {14, 2, true}, {365, 53, true},
	} {
		p, err := l.Progress(ctx, u.ID, c.days)
		if (err == nil) != c.ok {
			t.Errorf("days %d: err %v", c.days, err)
			continue
		}
		if !c.ok {
			if k := kerr(err); k == nil || k.Field != "days" {
				t.Errorf("days %d: not a field error: %v", c.days, err)
			}
			continue
		}
		if len(p.Speaking) != c.blocks {
			t.Errorf("days %d: %d blocks, want %d", c.days, len(p.Speaking), c.blocks)
		}
		if n := p.To.Sub(p.From) + 1; c.days != 0 && n != c.days {
			t.Errorf("days %d: range covers %d days", c.days, n)
		}
		for _, w := range p.Speaking {
			if w.AvgJPStretchMin != nil || w.AvgEnglishSwitches != nil {
				t.Errorf("days %d: averages without lessons %+v", c.days, w)
			}
		}
	}
}

func qaPlanStartAtMidnight(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := freshLearner(t, db)
	one := PlanInput{Title: "One", Goal: "g", Units: []UnitInput{{Week: 1, Situation: "s", CanDo: "c", Checkpoint: "k"}}}
	clk.set("2026-12-09T23:59:59")
	got := must[PlanSaved](t)(l.SetCoursePlan(ctx, u.ID, one))
	if got.StartDate.String() != "2026-12-09" || got.EndDate.String() != "2026-12-15" {
		t.Errorf("before midnight: %s..%s", got.StartDate, got.EndDate)
	}
	clk.set("2026-12-10T00:00:00") // 18:30 UTC on 12-09
	one.ReplaceExisting = true
	got = must[PlanSaved](t)(l.SetCoursePlan(ctx, u.ID, one))
	if got.StartDate.String() != "2026-12-10" {
		t.Errorf("at midnight: %s", got.StartDate)
	}
	// End dates cross a month and a year.
	one.StartDate = "2026-12-28"
	one.Units = append(one.Units, UnitInput{Week: 2, Situation: "s", CanDo: "c", Checkpoint: "k"})
	if got = must[PlanSaved](t)(l.SetCoursePlan(ctx, u.ID, one)); got.EndDate.String() != "2027-01-10" {
		t.Errorf("end %s", got.EndDate)
	}
}

func qaPaceAtMidnight(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := freshLearner(t, db)
	in := twelveWeeks()
	in.StartDate = "2026-12-03"
	clk.set("2026-12-03T10:00:00")
	must[PlanSaved](t)(l.SetCoursePlan(ctx, u.ID, in))
	for _, c := range []struct {
		now    string
		pace   string
		behind int
	}{
		{"2026-12-03T00:30:00", "on_track", 0},
		{"2026-12-09T23:59:59", "on_track", 0},
		{"2026-12-10T00:00:00", "behind", 1},
		{"2026-12-24T00:00:00", "behind", 3},
	} {
		clk.set(c.now)
		p := must[Progress](t)(l.Progress(ctx, u.ID, 7))
		if p.Course == nil || p.Course.Pace != c.pace || p.Course.WeeksBehind != c.behind {
			t.Errorf("%s: %+v, want %s %d", c.now, p.Course, c.pace, c.behind)
		}
	}
}

func qaPlanLimits(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, _, u := freshLearner(t, db)
	unit := func(w int) UnitInput { return UnitInput{Week: w, Situation: "s", CanDo: "c", Checkpoint: "k"} }
	weeks := func(n int) []UnitInput {
		out := make([]UnitInput, n)
		for i := range out {
			out[i] = unit(n - i) // reverse order is fine
		}
		return out
	}
	ja := func(n int) string { return strings.Repeat("語", n) }
	for _, c := range []struct {
		name  string
		edit  func(*PlanInput)
		field string // empty: accepted
	}{
		{"title 120 runes", func(p *PlanInput) { p.Title = ja(120) }, ""},
		{"title 121 runes", func(p *PlanInput) { p.Title = ja(121) }, "title"},
		{"goal empty", func(p *PlanInput) { p.Goal = "" }, ""},
		{"goal 201", func(p *PlanInput) { p.Goal = ja(201) }, "goal"},
		{"situation 300", func(p *PlanInput) { p.Units[0].Situation = ja(300) }, ""},
		{"situation 301", func(p *PlanInput) { p.Units[0].Situation = ja(301) }, "units[0].situation"},
		{"can_do blank", func(p *PlanInput) { p.Units[0].CanDo = "  " }, "units[0].can_do"},
		{"grammar point 301", func(p *PlanInput) { p.Units[0].GrammarPoints = []string{ja(301)} }, "units[0].grammar_points[0]"},
		{"4 grammar points", func(p *PlanInput) { p.Units[0].GrammarPoints = []string{"a", "b", "c", "d"} }, ""},
		{"target 5", func(p *PlanInput) { p.Units[0].TargetWords = 5 }, ""},
		{"target 50", func(p *PlanInput) { p.Units[0].TargetWords = 50 }, ""},
		{"target -1", func(p *PlanInput) { p.Units[0].TargetWords = -1 }, "units[0].target_words"},
		{"52 units reversed", func(p *PlanInput) { p.Units = weeks(52) }, ""},
		{"week 0", func(p *PlanInput) { p.Units[0].Week = 0 }, "units"},
		{"week -1", func(p *PlanInput) { p.Units = []UnitInput{unit(-1)} }, "units"},
		{"start Feb 30", func(p *PlanInput) { p.StartDate = "2027-02-30" }, "start_date"},
		{"start no padding", func(p *PlanInput) { p.StartDate = "2027-1-4" }, "start_date"},
		{"NUL in title", func(p *PlanInput) { p.Title = "a\x00b" }, "title"},
		{"NUL in grammar", func(p *PlanInput) { p.Units[0].GrammarPoints = []string{"a\x00"} }, "units[0].grammar_points[0]"},
	} {
		in := PlanInput{Title: "t", Goal: "g", ReplaceExisting: true, Units: []UnitInput{unit(1), unit(2)}}
		c.edit(&in)
		_, err := l.SetCoursePlan(ctx, u.ID, in)
		switch k := kerr(err); {
		case c.field == "" && err != nil:
			t.Errorf("%s: rejected: %v", c.name, err)
		case c.field != "" && (k == nil || k.Field != c.field):
			t.Errorf("%s: want a field error on %s, got %v", c.name, c.field, err)
		}
	}
	// A rejected call leaves the last accepted plan active.
	b := must[Bundle](t)(l.Start(ctx, u.ID, "text", nil))
	if b.Course == nil || b.Course.TotalWeeks != 52 {
		t.Errorf("course after rejections %+v", b.Course)
	}
}

func qaPlanCrossUser(t *testing.T, db store.DB) {
	ctx := context.Background()
	la, clk, a := freshLearner(t, db)
	b := storetest.NewUser("other")
	if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, b); err != nil {
			return err
		}
		return tx.CreateProfile(ctx, b.ID)
	}); err != nil {
		t.Fatal(err)
	}
	must[PlanSaved](t)(la.SetCoursePlan(ctx, a.ID, twelveWeeks()))
	bb := must[Bundle](t)(la.Start(ctx, b.ID, "text", nil))
	if bb.Course != nil {
		t.Errorf("B sees A's course: %+v", bb.Course)
	}
	clk.add(10 * time.Minute)
	end := lessonInput("")
	end.UnitCompleted = true
	if _, err := la.End(ctx, b.ID, end); kerr(err) == nil || kerr(err).Field != "unit_completed" {
		t.Errorf("B completed a unit without a plan: %v", err)
	}
	// B's own plan needs no replace_existing, and B's words do not count toward A's unit.
	must[PlanSaved](t)(la.SetCoursePlan(ctx, b.ID, twelveWeeks()))
	must[Added](t)(la.Words.Add(ctx, b.ID, "", []WordInput{{Word: "名前", Reading: "なまえ", Meaning: "name"}}))
	clk.add(time.Minute)
	if _, err := la.End(ctx, b.ID, end); err != nil {
		t.Fatal(err)
	}
	clk.add(time.Minute)
	pa := must[Progress](t)(la.Progress(ctx, a.ID, 0))
	pb := must[Progress](t)(la.Progress(ctx, b.ID, 0))
	if pa.Course == nil || pa.Course.Week != 1 || pa.Course.WordsAdded != 0 || pa.Sessions != 0 || pa.Words.Total != 0 {
		t.Errorf("A after B's lesson: %+v course %+v", pa, pa.Course)
	}
	if pb.Course == nil || pb.Course.Week != 2 {
		t.Errorf("B: %+v", pb.Course)
	}
	// B's session id cannot be used by A.
	if _, err := la.End(ctx, a.ID, lessonInput(bb.SessionID.String())); kerr(err) == nil || kerr(err).Field != "session_id" {
		t.Errorf("A ended B's lesson: %v", err)
	}
}

func qaUnitCompletedRollsBack(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := freshLearner(t, db)
	b := must[Bundle](t)(l.Start(ctx, u.ID, "text", nil))
	clk.add(10 * time.Minute)
	in := lessonInput(b.SessionID.String())
	in.Mistakes = []MistakeInput{niDe}
	in.Profile = &ProfilePatch{TeachingNotesAppend: str("Short questions.")}
	in.UnitCompleted = true
	if _, err := l.End(ctx, u.ID, in); kerr(err) == nil || kerr(err).Field != "unit_completed" {
		t.Fatalf("want a unit_completed field error, got %v", err)
	}
	clk.add(time.Minute)
	again := must[Bundle](t)(l.Start(ctx, u.ID, "text", nil))
	if !again.Resumed || again.SessionID != b.SessionID {
		t.Errorf("the failed end_session closed the lesson")
	}
	if again.Stats.WordsTotal != 0 || len(again.FocusMistakes) != 0 || again.Learner.TeachingNotes != "" {
		t.Errorf("the failed end_session saved data: words %d mistakes %+v notes %q", again.Stats.WordsTotal, again.FocusMistakes, again.Learner.TeachingNotes)
	}
	// Without the flag the same lesson saves normally, mistakes included.
	in.UnitCompleted = false
	got := must[Ended](t)(l.End(ctx, u.ID, in))
	if got.Saved.Mistakes != 1 || got.Course != nil {
		t.Errorf("%+v", got)
	}
}

func qaPlanReplacedMidLesson(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := freshLearner(t, db)
	must[PlanSaved](t)(l.SetCoursePlan(ctx, u.ID, twelveWeeks()))
	must[Bundle](t)(l.Start(ctx, u.ID, "text", nil))
	must[Added](t)(l.Words.Add(ctx, u.ID, "", []WordInput{{Word: "名前", Reading: "なまえ", Meaning: "name"}}))
	repl := twelveWeeks()
	repl.Title, repl.ReplaceExisting = "Food", true
	repl.Units = repl.Units[:2]
	repl.Units[0].Situation = "cafe"
	must[PlanSaved](t)(l.SetCoursePlan(ctx, u.ID, repl))
	clk.add(20 * time.Minute)
	end := lessonInput("")
	end.UnitCompleted = true
	got := must[Ended](t)(l.End(ctx, u.ID, end))
	if got.Course == nil || got.Course.NextUnit == nil || got.Course.NextUnit.Week != 2 {
		t.Fatalf("%+v", got.Course)
	}
	clk.add(time.Hour)
	b := must[Bundle](t)(l.Start(ctx, u.ID, "text", nil))
	// 理由 from the end_session joined the new week 1; 名前 belongs to the archived plan.
	if b.Course == nil || b.Course.TotalWeeks != 2 || b.Course.Week != 2 || b.Course.WordsAdded != 0 {
		t.Errorf("%+v", b.Course)
	}
}

func qaConcurrentSetPlan(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, _, u := freshLearner(t, db)
	const n = 8
	for _, replace := range []bool{false, true} {
		var wg sync.WaitGroup
		errs := make([]error, n)
		for i := range n {
			wg.Add(1)
			go func() {
				defer wg.Done()
				in := twelveWeeks()
				in.ReplaceExisting = replace
				_, errs[i] = l.SetCoursePlan(ctx, u.ID, in)
			}()
		}
		wg.Wait()
		ok := 0
		for _, err := range errs {
			switch k := kerr(err); {
			case err == nil:
				ok++
			case k == nil || k.Field != "replace_existing":
				t.Errorf("replace %v: unexpected error %v", replace, err)
			}
		}
		if want := map[bool]int{false: 1, true: n}[replace]; ok != want {
			t.Errorf("replace %v: %d saved, want %d", replace, ok, want)
		}
	}
	if b := must[Bundle](t)(l.Start(ctx, u.ID, "text", nil)); b.Course == nil || b.Course.Week != 1 {
		t.Errorf("%+v", b.Course)
	}
}

// end_session that first closed the lesson without unit_completed, retried with it inside
// the window, completes the unit once.
func qaUnitCompletedOnRetry(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := freshLearner(t, db)
	must[PlanSaved](t)(l.SetCoursePlan(ctx, u.ID, twelveWeeks()))
	must[Bundle](t)(l.Start(ctx, u.ID, "text", nil))
	clk.add(20 * time.Minute)
	must[Ended](t)(l.End(ctx, u.ID, lessonInput("")))
	clk.add(time.Minute)
	in := lessonInput("")
	in.UnitCompleted = true
	for range 3 {
		got := must[Ended](t)(l.End(ctx, u.ID, in))
		if got.Course == nil || got.Course.NextUnit == nil || got.Course.NextUnit.Week != 2 {
			t.Fatalf("%+v", got.Course)
		}
		clk.add(time.Minute)
	}
	if p := must[Progress](t)(l.Progress(ctx, u.ID, 0)); p.Course == nil || p.Course.Week != 2 || p.Sessions != 1 {
		t.Errorf("%+v sessions %d", p.Course, p.Sessions)
	}
}
