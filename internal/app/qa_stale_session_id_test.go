package app

import (
	"context"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

// An open session idle for more than 3 hours, reached by its id, is revived instead of being
// auto-closed first: end_session then records wall-clock minutes (capped 120) and ended_at=now,
// and a 3-minute lesson becomes a practice day. Without the id, the same lesson would be
// auto-closed with 3 minutes (9.4, DEC-0027 "kept minutes").
func TestQA_StaleSessionIDRevived(t *testing.T) {
	e := probeSetup(t, func(*testing.T) store.DB { return memstore.New() })
	ctx := context.Background()
	e.clock.set("2026-12-09T19:00:00")
	s := start(t, e, "text")
	e.clock.add(3 * time.Minute)
	if _, err := resolveIn(t, e, s.Session.ID.String(), ForWrite); err != nil {
		t.Fatal(err)
	}
	lastActivity := e.clock.Now()
	e.clock.set("2026-12-09T23:30:00") // 4h27m idle
	ended, err := e.s.End(ctx, e.user.ID, s.Session.ID.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if ended.Minutes != 3 || !ended.EndedAt.Equal(lastActivity) {
		t.Errorf("stale lesson by id: minutes %d ended %s, want 3 and %s", ended.Minutes, ended.EndedAt, lastActivity)
	}
	if got, _ := e.s.Streak(ctx, e.user.ID); got.PracticedToday {
		t.Errorf("a 3-minute abandoned lesson became a practice day: %+v", got)
	}
}
