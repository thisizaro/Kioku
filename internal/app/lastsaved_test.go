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

func TestLastSaved(t *testing.T) { lastSavedCheck(t, memstore.New()) }

// start_session tells Claude when the last lesson was saved and what it saved, in the
// learner's local time, so the learner can trust that the memory is current.
func lastSavedCheck(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, db)

	first, err := l.Start(ctx, u.ID, "text", nil)
	if err != nil {
		t.Fatal(err)
	}
	if first.LastSaved == nil || first.LastSaved.At.Format("2006-01-02 15:04 MST") != "2026-12-08 19:25 IST" ||
		first.LastSaved.Words != 1 || first.LastSaved.Reviews != 2 || first.LastSaved.Mistakes != 0 {
		t.Fatalf("seeded lesson: %+v", first.LastSaved)
	}
	// The open lesson itself never counts as saved.
	if _, err := l.Sessions.End(ctx, u.ID, "", nil); err != nil {
		t.Fatal(err)
	}

	clk.set("2026-12-09T23:30:00")
	b, err := l.Start(ctx, u.ID, "voice", nil)
	if err != nil {
		t.Fatal(err)
	}
	clk.add(18 * time.Minute)
	in := lessonInput(b.SessionID.String())
	in.Mistakes = []MistakeInput{niDe}
	if _, err := l.End(ctx, u.ID, in); err != nil {
		t.Fatal(err)
	}

	clk.set("2026-12-10T08:00:00")
	next, err := l.Start(ctx, u.ID, "text", nil)
	if err != nil {
		t.Fatal(err)
	}
	got := next.LastSaved
	if got == nil || got.Words != 1 || got.Reviews != 2 || got.Mistakes != 1 ||
		got.At.Format("2006-01-02 15:04 MST") != "2026-12-09 23:48 IST" {
		t.Errorf("after a saved lesson: %+v", got)
	}
}

func TestLastSavedNothingOnAFirstLesson(t *testing.T) {
	ctx := context.Background()
	db := memstore.New()
	u := storetest.NewUser("New")
	if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		return tx.CreateProfile(ctx, u.ID)
	}); err != nil {
		t.Fatal(err)
	}
	clk := &clockAt{}
	clk.set("2026-12-09T08:00:00")
	l := NewLessons(db, clk, srs.NewScheduler())
	b, err := l.Start(ctx, u.ID, "text", nil)
	if err != nil || b.LastSaved != nil {
		t.Errorf("%+v %v", b.LastSaved, err)
	}
}
