package app

import (
	"context"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

// start_session after 90 idle minutes opens a second lesson but leaves the first one open.
// end_session without an id closes the new lesson; its retry (lost reply, DEC-0027) then
// resolves to the OLD open lesson instead of the one just closed, so the retried reviews and
// words would be saved again under another session (AC-4.2).
func TestQA_EndRetryReachesOlderOpenLesson(t *testing.T) {
	e := probeSetup(t, func(*testing.T) store.DB { return memstore.New() })
	ctx := context.Background()
	e.clock.set("2026-12-09T10:00:00")
	old := start(t, e, "text")
	e.clock.set("2026-12-09T11:35:00")
	lesson := start(t, e, "text")
	if lesson.Resumed {
		t.Fatal("resumed after 95 minutes")
	}
	e.clock.set("2026-12-09T11:50:00")
	first, err := e.s.End(ctx, e.user.ID, "", nil)
	if err != nil || first.ID != lesson.Session.ID {
		t.Fatalf("first end: %+v %v", first, err)
	}
	e.clock.add(2 * time.Minute)
	retry, err := e.s.End(ctx, e.user.ID, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	if retry.ID != lesson.Session.ID {
		t.Errorf("retry closed session %s (the 10:00 one is %s), want the lesson just closed %s; minutes %d",
			retry.ID, old.Session.ID, lesson.Session.ID, retry.Minutes)
	}
}
