package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/srs"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

func dashboardSuite(t *testing.T, open func(*testing.T) store.DB) {
	for name, f := range map[string]func(*testing.T, store.DB){
		"today":     dashToday,
		"today new": dashTodayNew,
		"words":     dashWords,
		"mistakes":  dashMistakes,
		"plan":      dashPlan,
		"sessions":  dashSessions,
		"read only": dashReadOnly,
	} {
		t.Run(name, func(t *testing.T) { f(t, open(t)) })
	}
}

func TestDashboard(t *testing.T) {
	dashboardSuite(t, func(*testing.T) store.DB { return memstore.New() })
}

func dashToday(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	v, err := l.Today(context.Background(), u.ID)
	if err != nil {
		t.Fatal(err)
	}
	if v.Name != "Aranya" || v.Date.String() != "2026-12-09" || v.Streak.Current != 2 || v.Streak.PracticedToday || v.Course != nil {
		t.Errorf("%+v", v)
	}
	if v.DueToday < 1 || v.DueTomorrow < v.DueToday || v.Last == nil || v.Last.NextPlan != "Practise 好き/嫌い with reasons." || v.Last.DaysAgo != 1 {
		t.Errorf("due %d/%d last %+v", v.DueToday, v.DueTomorrow, v.Last)
	}
	// Both seeded lessons (20 and 25 minutes) fall in the last 7 local days.
	if v.SpeakingMinutes != 45 || v.Words != 4 {
		t.Errorf("speaking %d words %d", v.SpeakingMinutes, v.Words)
	}
	// The last lesson ended 2026-12-08 19:25 local time with one new word and two reviews.
	if v.Saved == nil || v.Saved.At.Format("Mon 15:04") != "Tue 19:25" || v.Saved.Words != 1 || v.Saved.Reviews != 2 || v.Saved.Mistakes != 0 {
		t.Errorf("saved %+v", v.Saved)
	}
	setPlan(t, l, u, twelveWeeks())
	if v, _ := l.Today(context.Background(), u.ID); v.Course == nil || v.Course.Week != 1 {
		t.Errorf("course %+v", v.Course)
	}
}

func dashWords(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	all, err := l.WordList(context.Background(), u.ID, "", "")
	if err != nil || all.Total != 4 || all.Matching != 4 || len(all.Rows) != 4 || all.Rows[0].Word != "好き" {
		t.Fatalf("%+v %v", all, err)
	}
	found, err := l.WordList(context.Background(), u.ID, "convenient", "")
	if err != nil || len(found.Rows) != 1 || found.Rows[0].Word != "便利" || found.Rows[0].State == "" {
		t.Errorf("search %+v %v", found, err)
	}
	if kana, _ := l.WordList(context.Background(), u.ID, "sagasu", ""); len(kana.Rows) != 1 || kana.Rows[0].Word != "探す" {
		t.Errorf("romaji %+v", kana)
	}
	lapsed, err := l.WordList(context.Background(), u.ID, "", "lapsed")
	// 探す failed while it was still new, which FSRS does not count as a lapse; the store
	// contract covers the filter itself.
	if err != nil || lapsed.Matching != 0 || lapsed.Total != 4 {
		t.Errorf("lapsed %+v %v", lapsed, err)
	}
	if due, _ := l.WordList(context.Background(), u.ID, "", "due"); due.Matching < 1 {
		t.Errorf("due %+v", due)
	}
	for _, f := range []string{"other", "a\x00"} {
		_, err := l.WordList(context.Background(), u.ID, "", f)
		var k *domain.KiokuError
		if !errors.As(err, &k) {
			t.Errorf("filter %q: %v", f, err)
		}
	}
}

func dashMistakes(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	logM(t, l, u, niDe)
	use := MistakeInput{PatternKey: niDe.PatternKey, Category: "particle", Kind: "correct_use"}
	for range 3 {
		clk.add(24 * time.Hour) // fixed needs three different days
		logM(t, l, u, use)
	}
	ms, err := l.MistakeList(context.Background(), u.ID)
	if err != nil || len(ms) != 1 || ms[0].Status != "fixed" || ms[0].ExampleWrong == "" {
		t.Errorf("%+v %v", ms, err)
	}
}

func dashPlan(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	if p, err := l.PlanView(context.Background(), u.ID); err != nil || p != nil {
		t.Fatalf("no plan: %+v %v", p, err)
	}
	setPlan(t, l, u, twelveWeeks())
	p, err := l.PlanView(context.Background(), u.ID)
	if err != nil || p == nil || len(p.Units) != 12 || p.Units[0].Status != "current" || p.Units[11].Status != "upcoming" ||
		p.End.String() != "2027-03-02" || p.Course == nil {
		t.Errorf("%+v %v", p, err)
	}
}

func dashSessions(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	clk.add(10 * time.Minute)
	if _, err := l.End(context.Background(), u.ID, lessonInput("")); err != nil {
		t.Fatal(err)
	}
	rows, err := l.SessionLog(context.Background(), u.ID)
	if err != nil || len(rows) != 3 || rows[0].Date.String() != "2026-12-09" || rows[2].Date.String() != "2026-12-07" {
		t.Fatalf("%+v %v", rows, err)
	}
	if rows[0].Summary != "Talked about Naruto." || rows[0].Stretch == nil || *rows[0].Stretch != 4.5 || rows[0].Switches == nil || *rows[0].Switches != 2 {
		t.Errorf("latest %+v", rows[0])
	}
	if rows[2].Stretch != nil || rows[2].Switches != nil || rows[2].Minutes != 20 {
		t.Errorf("no metrics %+v", rows[2])
	}
}

// The dashboard only reads: opening it must not start a lesson or count toward the streak.
func dashReadOnly(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	for range 2 {
		if _, err := l.Today(context.Background(), u.ID); err != nil {
			t.Fatal(err)
		}
	}
	rows, _ := l.SessionLog(context.Background(), u.ID)
	b, _ := l.Start(context.Background(), u.ID, "text", nil)
	if len(rows) != 2 || b.Resumed {
		t.Errorf("the dashboard opened a lesson: %d rows, resumed %v", len(rows), b.Resumed)
	}
}

// A learner who has not finished a lesson yet gets no saved-lesson line and no speaking time.
func dashTodayNew(t *testing.T, db store.DB) {
	ctx := context.Background()
	clk := &clockAt{}
	clk.set("2026-12-09T10:00:00")
	u := storetest.NewUser("Mei")
	if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		return tx.CreateProfile(ctx, u.ID)
	}); err != nil {
		t.Fatal(err)
	}
	l := NewLessons(db, clk, srs.NewScheduler())
	v, err := l.Today(ctx, u.ID)
	if err != nil || v.Last != nil || v.Saved != nil || v.Words != 0 || v.SpeakingMinutes != 0 {
		t.Fatalf("empty learner %+v %v", v, err)
	}
	if _, err := l.Words.Add(ctx, u.ID, "", []WordInput{{Word: "猫", Reading: "ねこ", Meaning: "cat"}}); err != nil {
		t.Fatal(err)
	}
	if v, err = l.Today(ctx, u.ID); err != nil || v.Words != 1 || v.Last != nil || v.Saved != nil {
		t.Errorf("words but no finished lesson %+v %v", v, err)
	}
}
