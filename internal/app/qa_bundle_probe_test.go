package app

// QA probes for T1.8 (context bundle). Runs on memstore here and on Postgres through
// qa_bundle_probe_integration_test.go.

import (
	"context"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/srs"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

func probeLearner(t *testing.T, db store.DB, name string) (*Lessons, *clockAt, store.User) {
	t.Helper()
	u := storetest.NewUser(name)
	if err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		return tx.CreateProfile(ctx, u.ID)
	}); err != nil {
		t.Fatal(err)
	}
	clk := &clockAt{}
	return NewLessons(db, clk, srs.NewScheduler()), clk, u
}

func itemWords(b Bundle) []string {
	var out []string
	for _, it := range b.Reviews.Items {
		out = append(out, it.Word)
	}
	return out
}

func bundleProbeSuite(t *testing.T, open func(*testing.T) store.DB) {
	ctx := context.Background()

	// 16.3: a card due at 2026-12-09 01:00 IST is due at 00:05 IST on 12-09 but not at
	// 23:55 IST on 12-08. New cards are due at the start of the next local day, so a word
	// taught on 12-08 is due from 00:00 IST 12-09.
	t.Run("due today follows IST midnight", func(t *testing.T) {
		for _, c := range []struct {
			now  string
			want int
		}{{"2026-12-08T23:55:00", 0}, {"2026-12-09T00:05:00", 1}} {
			l, clk, u := probeLearner(t, open(t), "a")
			clk.set("2026-12-08T10:00:00")
			if _, err := l.Words.Add(ctx, u.ID, "", []WordInput{{Word: "探す", Reading: "さがす", Meaning: "look for"}}); err != nil {
				t.Fatal(err)
			}
			clk.set(c.now)
			b, err := l.Start(ctx, u.ID, "text", nil)
			if err != nil || b.Reviews.DueTotal != c.want || len(b.Reviews.Items) != c.want {
				t.Errorf("%s: due %d items %d, want %d (%v)", c.now, b.Reviews.DueTotal, len(b.Reviews.Items), c.want, err)
			}
		}
	})

	// days_left flips at IST midnight, not UTC midnight (00:01 IST is 18:31 UTC the day before).
	t.Run("days left across IST midnight", func(t *testing.T) {
		for _, c := range []struct {
			now  string
			want int
		}{{"2026-12-09T23:59:00", 1}, {"2026-12-10T00:01:00", 0}, {"2026-12-10T05:29:00", 0}} {
			db := open(t)
			l, clk, u := probeLearner(t, db, "a")
			setDeadline(t, db, u, "2026-12-10")
			clk.set(c.now)
			b, err := l.Start(ctx, u.ID, "text", nil)
			if err != nil || b.Learner.DaysLeft != c.want {
				t.Errorf("%s: days left %d, want %d (%v)", c.now, b.Learner.DaysLeft, c.want, err)
			}
		}
	})

	// days_ago uses the session's local_date, so a lesson finished at 23:50 IST is
	// "yesterday" at 00:10 IST.
	t.Run("days ago across IST midnight", func(t *testing.T) {
		l, clk, u := probeLearner(t, open(t), "a")
		clk.set("2026-12-08T23:30:00")
		if _, err := l.Words.Add(ctx, u.ID, "", []WordInput{{Word: "便利", Reading: "べんり", Meaning: "convenient"}}); err != nil {
			t.Fatal(err)
		}
		clk.set("2026-12-08T23:50:00")
		if _, err := l.Sessions.End(ctx, u.ID, "", nil); err != nil {
			t.Fatal(err)
		}
		clk.set("2026-12-09T00:10:00")
		b, err := l.Start(ctx, u.ID, "text", nil)
		if err != nil || b.LastSession == nil || b.LastSession.DaysAgo != 1 || b.Streak.Current != 1 || b.Streak.PracticedToday {
			t.Errorf("%+v %+v %v", b.LastSession, b.Streak, err)
		}
	})

	// minutes_last_7d: the window is the last 7 local days including today. A session
	// starting 23:50 IST on day -7 is outside, one at 00:10 IST on day -6 is inside.
	t.Run("stats window starts at IST midnight", func(t *testing.T) {
		l, clk, u := probeLearner(t, open(t), "a")
		for _, start := range []string{"2026-12-02T23:50:00", "2026-12-03T00:10:00"} {
			clk.set(start)
			if _, err := l.Sessions.Start(ctx, u.ID, "text"); err != nil {
				t.Fatal(err)
			}
			clk.add(9 * time.Minute)
			if _, err := l.Sessions.End(ctx, u.ID, "", nil); err != nil {
				t.Fatal(err)
			}
		}
		clk.set("2026-12-09T21:00:00")
		b, err := l.Start(ctx, u.ID, "text", nil)
		if err != nil || b.Stats.MinutesLast7d != 9 || b.Stats.SessionsTotal != 2 {
			t.Errorf("stats %+v %v", b.Stats, err)
		}
	})

	// Another learner's words, sessions and notes never show up.
	t.Run("cross-user isolation", func(t *testing.T) {
		db := open(t)
		la, clk, a := probeLearner(t, db, "a")
		_, _, bu := probeLearner(t, db, "b")
		clk.set("2026-12-08T10:00:00")
		if _, err := la.Words.Add(ctx, a.ID, "", []WordInput{{Word: "探す", Reading: "さがす", Meaning: "look for"}}); err != nil {
			t.Fatal(err)
		}
		clk.add(10 * time.Minute)
		if _, err := la.Sessions.End(ctx, a.ID, "", nil); err != nil {
			t.Fatal(err)
		}
		clk.set("2026-12-09T10:00:00")
		b, err := la.Start(ctx, bu.ID, "text", nil)
		if err != nil || b.LastSession != nil || b.Reviews.DueTotal != 0 || b.Stats != (BundleStats{}) || b.Streak.Longest != 0 || b.Learner.Name != "b" {
			t.Errorf("b sees a: %+v %v", b, err)
		}
	})
}

// setDeadline needs SQL: no store method writes the profile before M2.
func setDeadline(t *testing.T, db store.DB, u store.User, d string) {
	t.Helper()
	if _, ok := db.(*memstore.DB); ok {
		t.Skip("memstore has no profile writer before M2")
	}
	setDeadlinePG(t, db, u, d)
}

var setDeadlinePG = func(t *testing.T, db store.DB, u store.User, d string) { t.Skip("no postgres") }

func TestProbeBundle(t *testing.T) {
	bundleProbeSuite(t, func(*testing.T) store.DB { return memstore.New() })
}
