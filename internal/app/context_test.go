package app

import (
	"context"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/srs"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

// seededLearner gives a learner three days of lessons: words taught on 12-07 and 12-08,
// reviews on 12-08, notes on the last lesson.
func seededLearner(t *testing.T, db store.DB) (*Lessons, *clockAt, store.User) {
	t.Helper()
	ctx := context.Background()
	clk := &clockAt{}
	u := storetest.NewUser("Aranya")
	if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		return tx.CreateProfile(ctx, u.ID)
	}); err != nil {
		t.Fatal(err)
	}
	l := NewLessons(db, clk, srs.NewScheduler())
	clk.set("2026-12-07T19:00:00")
	if _, err := l.Words.Add(ctx, u.ID, "", []WordInput{
		{Word: "探す", Reading: "さがす", Meaning: "to look for", ExampleJA: "鍵を探す。"},
		{Word: "便利", Reading: "べんり", Meaning: "convenient"},
		{Word: "毎日", Reading: "まいにち", Meaning: "every day"},
	}); err != nil {
		t.Fatal(err)
	}
	clk.add(20 * time.Minute)
	if _, err := l.Sessions.End(ctx, u.ID, "", nil); err != nil {
		t.Fatal(err)
	}
	clk.set("2026-12-08T19:00:00")
	if _, err := l.Reviews.Record(ctx, u.ID, "", []ReviewInput{{Word: "探す", Result: "failed"}, {Word: "便利", Result: "recalled"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Words.Add(ctx, u.ID, "", []WordInput{{Word: "好き", Reading: "すき", Meaning: "liked"}}); err != nil {
		t.Fatal(err)
	}
	clk.add(25 * time.Minute)
	last, err := l.Sessions.End(ctx, u.ID, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return tx.SetSessionNotes(ctx, last.ID, store.SessionNotes{
			Summary: "Talked about Naruto; struggled with を vs が with 好き.", NextPlan: "Practise 好き/嫌い with reasons.",
			GoodSentences: []string{"ナルトが好きです。"}, LongestJPStretchMin: 3.5, EnglishSwitches: 4,
		})
	}); err != nil {
		t.Fatal(err)
	}
	clk.set("2026-12-09T21:40:00")
	return l, clk, u
}

func TestBundle(t *testing.T) { bundleCheck(t, memstore.New()) }

func bundleCheck(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, _, u := seededLearner(t, db)
	b, err := l.Start(ctx, u.ID, "voice", nil)
	if err != nil {
		t.Fatal(err)
	}
	if b.Resumed || b.Mode != "voice" || b.Today.Date.String() != "2026-12-09" || b.Today.Time != "21:40" || b.Today.Zone != "IST" {
		t.Errorf("today %+v", b)
	}
	if !b.OnboardingNeeded || b.Learner.Name != "Aranya" || !b.Learner.Romaji {
		t.Errorf("learner %+v", b.Learner)
	}
	if b.Streak.Current != 2 || b.Streak.PracticedToday {
		t.Errorf("streak %+v", b.Streak)
	}
	if b.LastSession == nil || b.LastSession.DaysAgo != 1 || b.LastSession.NextPlan != "Practise 好き/嫌い with reasons." {
		t.Errorf("last session %+v", b.LastSession)
	}
	// 毎日 and 好き are due (new); 探す failed yesterday and is due again; 便利 is not yet due.
	var words []string
	for _, r := range b.Reviews.Items {
		words = append(words, r.Word)
	}
	if b.Reviews.DueTotal != 3 || len(words) != 3 || words[0] == "探す" {
		t.Errorf("reviews %+v", b.Reviews)
	}
	for _, r := range b.Reviews.Items {
		if r.Word == "探す" && (r.LastResult != "failed" || r.Lapses != 0 || r.ExampleJA != "鍵を探す。") { // failing a new card is not a lapse in FSRS
			t.Errorf("%+v", r)
		}
	}
	if b.Stats != (BundleStats{WordsTotal: 4, SessionsTotal: 2, MinutesLast7d: 45}) {
		t.Errorf("stats %+v", b.Stats)
	}
	again, err := l.Start(ctx, u.ID, "voice", nil)
	if err != nil || !again.Resumed || again.SessionID != b.SessionID {
		t.Errorf("resume %+v %v", again, err)
	}
}

func TestBundleCaps(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		mode string
		max  *int
		want int
	}{{"voice", nil, 10}, {"text", nil, 15}, {"mixed", nil, 15}, {"text", ptr(0), 0}, {"text", ptr(30), 30}} {
		db := memstore.New()
		l, clk, u := seededLearner(t, db)
		clk.set("2026-12-08T19:00:00")
		var in []WordInput
		for i := range 40 {
			in = append(in, WordInput{Word: string(rune('ア' + i)), Reading: "か", Meaning: "m"})
		}
		if _, err := l.Words.Add(ctx, u.ID, "", in); err != nil {
			t.Fatal(err)
		}
		clk.set("2026-12-10T21:40:00")
		b, err := l.Start(ctx, u.ID, c.mode, c.max)
		if err != nil || len(b.Reviews.Items) != c.want || b.Reviews.DueTotal != 43 { // 毎日, 好き, 探す and the 40 new words; 便利 is due 12-11
			t.Errorf("%s %v: %d items of %d, %v", c.mode, c.max, len(b.Reviews.Items), b.Reviews.DueTotal, err)
		}
	}
	db := memstore.New()
	l, _, u := seededLearner(t, db)
	for _, bad := range []int{-1, 31} {
		if _, err := l.Start(ctx, u.ID, "text", &bad); err == nil {
			t.Errorf("max_reviews %d accepted", bad)
		}
	}
}

func TestBundleForANewLearner(t *testing.T) {
	ctx := context.Background()
	db := memstore.New()
	clk := &clockAt{}
	clk.set("2026-12-09T08:00:00")
	u := storetest.NewUser("New")
	if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		return tx.CreateProfile(ctx, u.ID)
	}); err != nil {
		t.Fatal(err)
	}
	b, err := NewLessons(db, clk, srs.NewScheduler()).Start(ctx, u.ID, "", nil)
	if err != nil || b.LastSession != nil || b.Reviews.DueTotal != 0 || b.Reviews.Items == nil || b.Streak.Current != 0 {
		t.Errorf("%+v %v", b, err)
	}
}

func ptr(n int) *int { return &n }
