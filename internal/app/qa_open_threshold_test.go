package app

import (
	"context"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

// The open session counts toward the streak by floor(last_activity - started_at), a closed
// one by ceil (8.7). A lesson with activity at 4m30s is not a practice day while open but is
// one once end_session closes it at that same instant.
func TestQA_OpenSessionThresholdRoundsDown(t *testing.T) {
	e := probeSetup(t, func(*testing.T) store.DB { return memstore.New() })
	ctx := context.Background()
	s := start(t, e, "text")
	e.clock.add(4*time.Minute + 30*time.Second)
	if _, err := resolveIn(t, e, s.Session.ID.String(), ForWrite); err != nil {
		t.Fatal(err)
	}
	open, _ := e.s.Streak(ctx, e.user.ID)
	if _, err := e.s.End(ctx, e.user.ID, s.Session.ID.String(), nil); err != nil {
		t.Fatal(err)
	}
	closed, _ := e.s.Streak(ctx, e.user.ID)
	if open.PracticedToday != closed.PracticedToday {
		t.Errorf("same 4m30s of activity: open %+v, closed %+v", open, closed)
	}
}
