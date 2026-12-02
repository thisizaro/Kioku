package app

import (
	"context"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

// Reproduced T1.8 defects; run with: go test -tags defect -run TestDefect ./internal/app/
func defectBundleSuite(t *testing.T, open func(*testing.T) store.DB) {
	ctx := context.Background()
	// Calling start_session again in the same lesson (AC-1.2) must give the same due list:
	// the learner has not reviewed anything in between. 40 new words share one due time and
	// retrievability 0, so only a deterministic tie-break keeps the cap stable.
	t.Run("resume returns the same due words", func(t *testing.T) {
		l, clk, u := probeLearner(t, open(t), "a")
		clk.set("2026-12-08T10:00:00")
		var in []WordInput
		for i := range 30 {
			in = append(in, WordInput{Word: fmt.Sprintf("語%02d", i), Reading: "ご", Meaning: "m"})
		}
		if _, err := l.Words.Add(ctx, u.ID, "", in); err != nil {
			t.Fatal(err)
		}
		clk.set("2026-12-09T10:00:00")
		first, err := l.Start(ctx, u.ID, "voice", nil)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 5 {
			clk.add(time.Minute)
			again, err := l.Start(ctx, u.ID, "voice", nil)
			if err != nil || !again.Resumed {
				t.Fatal(err)
			}
			if !slices.Equal(itemWords(first), itemWords(again)) {
				t.Fatalf("call %d: due list changed on resume:\n%v\n%v", i+2, itemWords(first), itemWords(again))
			}
		}
	})

	// AC-1.1: the bundle carries the last lesson's summary and next plan. A start_session
	// that was opened and then abandoned (no words, no reviews, auto-closed later) must not
	// replace that lesson as "last lesson" nor count as a lesson.
	t.Run("abandoned empty session hides the last real lesson", func(t *testing.T) {
		db := open(t)
		l, clk, u := probeLearner(t, db, "a")
		clk.set("2026-12-08T19:00:00")
		if _, err := l.Words.Add(ctx, u.ID, "", []WordInput{{Word: "便利", Reading: "べんり", Meaning: "convenient"}}); err != nil {
			t.Fatal(err)
		}
		clk.add(20 * time.Minute)
		real, err := l.Sessions.End(ctx, u.ID, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			return tx.SetSessionNotes(ctx, real.ID, store.SessionNotes{Summary: "Talked about Naruto.", NextPlan: "Practise 好き.", EnglishSwitches: -1})
		}); err != nil {
			t.Fatal(err)
		}
		clk.set("2026-12-09T10:00:00")
		if _, err := l.Start(ctx, u.ID, "voice", nil); err != nil { // the learner opens the app and leaves
			t.Fatal(err)
		}
		clk.set("2026-12-09T19:00:00")
		b, err := l.Start(ctx, u.ID, "voice", nil)
		if err != nil {
			t.Fatal(err)
		}
		if b.LastSession == nil || b.LastSession.NextPlan != "Practise 好き." {
			t.Errorf("last session is the empty one: %+v", b.LastSession)
		}
		if b.Stats.SessionsTotal != 1 {
			t.Errorf("empty session counted: lesson number %d", b.Stats.SessionsTotal+1)
		}
	})
}

func TestQA_BundleOnMemstore(t *testing.T) {
	defectBundleSuite(t, func(*testing.T) store.DB { return memstore.New() })
}
