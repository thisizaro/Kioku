package app

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

// probeSetup mirrors sessionSuite's setup so probes run on either store.
func probeSetup(t *testing.T, open func(*testing.T) store.DB) *env {
	t.Helper()
	e := &env{db: open(t), clock: &clockAt{}, user: storetest.NewUser("a")}
	e.clock.set("2026-12-09T20:00:00")
	if err := e.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error { return tx.CreateUser(ctx, e.user) }); err != nil {
		t.Fatal(err)
	}
	e.s = &Sessions{DB: e.db, Clock: e.clock}
	return e
}

func probeSuite(t *testing.T, open func(*testing.T) store.DB) {
	for name, f := range map[string]func(*testing.T, *env){
		"resolve auto-closes past 3h":           probeResolvePast3h,
		"write after end is a new lesson":       probeWriteAfterEnd,
		"explicit id touches open session":      probeExplicitTouch,
		"foreign id via End leaves owner alone": probeForeignEnd,
		"concurrent implicit resolve":           probeConcurrentResolve,
		"concurrent end without id":             probeConcurrentEnd,
		"midnight lesson counts for start day":  probeMidnightLesson,
		"clock behind start gives 0 minutes":    probeClockBehind,
		"start ignores closed lesson":           probeStartAfterEnd,
		"empty streak":                          probeEmptyStreak,
	} {
		t.Run(name, func(t *testing.T) { f(t, probeSetup(t, open)) })
	}
}

func TestProbeSessions(t *testing.T) {
	probeSuite(t, func(*testing.T) store.DB { return memstore.New() })
}

// 9.4: without an id, use the open session with last_activity_at > now-3h; else a new one.
func probeResolvePast3h(t *testing.T, e *env) {
	first, err := resolveIn(t, e, "", ForWrite)
	if err != nil {
		t.Fatal(err)
	}
	e.clock.add(3*time.Hour + time.Second)
	next, err := resolveIn(t, e, "", ForWrite)
	if err != nil || next.ID == first.ID {
		t.Fatalf("idle 3h1s session reused: %+v %v", next, err)
	}
	if old := get(t, e, first.ID); old.Status != store.SessionAutoClosed || !old.EndedAt.Equal(first.StartedAt) {
		t.Errorf("not auto-closed: %+v", old)
	}
}

// DEC-0027: only end_session reaches a lesson closed in the last 10 minutes.
func probeWriteAfterEnd(t *testing.T, e *env) {
	ended, err := e.s.End(context.Background(), e.user.ID, "", nil)
	if err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Minute)
	w, err := resolveIn(t, e, "", ForWrite)
	if err != nil || w.ID == ended.ID || w.Status != store.SessionOpen {
		t.Errorf("write right after end: %+v %v", w, err)
	}
}

func probeExplicitTouch(t *testing.T, e *env) {
	s := start(t, e, "text")
	e.clock.add(80 * time.Minute)
	if _, err := resolveIn(t, e, s.Session.ID.String(), ForWrite); err != nil {
		t.Fatal(err)
	}
	if got := get(t, e, s.Session.ID); !got.LastActivityAt.Equal(e.clock.Now()) {
		t.Errorf("explicit id not touched: %+v", got)
	}
	e.clock.add(80 * time.Minute) // 160 min after start, 80 after the touch
	if again := start(t, e, "text"); !again.Resumed || again.Session.ID != s.Session.ID {
		t.Errorf("touch by id did not extend the resume window: %+v", again)
	}
}

func probeForeignEnd(t *testing.T, e *env) {
	other := storetest.NewUser("b")
	foreign := storetest.NewSession(other.ID, e.clock.Now(), domain.Date{Year: 2026, Month: time.December, Day: 9})
	if err := e.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, other); err != nil {
			return err
		}
		return tx.CreateSession(ctx, foreign)
	}); err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Minute)
	m := 30
	_, err := e.s.End(context.Background(), e.user.ID, foreign.ID.String(), &m)
	var k *domain.KiokuError
	if !errors.As(err, &k) || k.Field != "session_id" {
		t.Errorf("foreign id: %v", err)
	}
	var got store.Session
	if err := e.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		var err error
		got, err = tx.Session(ctx, other.ID, foreign.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got.Status != store.SessionOpen || got.Minutes != 0 || !got.LastActivityAt.Equal(foreign.LastActivityAt) {
		t.Errorf("owner's session changed: %+v", got)
	}
	// and A gets no session out of it
	if err := e.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		_, err := tx.LatestSession(ctx, e.user.ID, store.SessionOpen)
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("failed End left a session for A: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// PLAN architect note: concurrent implicit start opens one session.
func probeConcurrentResolve(t *testing.T, e *env) {
	var wg sync.WaitGroup
	ids := make(chan uuid.UUID, 8)
	for range 8 {
		wg.Go(func() {
			var s store.Session
			err := e.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
				u, err := tx.LockUser(ctx, e.user.ID)
				if err != nil {
					return err
				}
				s, err = e.s.Resolve(ctx, tx, u, "", ForWrite)
				return err
			})
			if err != nil {
				t.Error(err)
				return
			}
			ids <- s.ID
		})
	}
	wg.Wait()
	close(ids)
	seen := map[uuid.UUID]bool{}
	for id := range ids {
		seen[id] = true
	}
	if len(seen) != 1 {
		t.Errorf("%d sessions opened by concurrent implicit writes", len(seen))
	}
}

// Two end_session calls without an id at once (a client retry racing the original).
func probeConcurrentEnd(t *testing.T, e *env) {
	var wg sync.WaitGroup
	ids := make(chan uuid.UUID, 4)
	for range 4 {
		wg.Go(func() {
			s, err := e.s.End(context.Background(), e.user.ID, "", nil)
			if err != nil {
				t.Error(err)
				return
			}
			ids <- s.ID
		})
	}
	wg.Wait()
	close(ids)
	seen := map[uuid.UUID]bool{}
	for id := range ids {
		seen[id] = true
	}
	if len(seen) != 1 {
		t.Errorf("%d sessions for one racing end_session", len(seen))
	}
}

// 9.7: a lesson crossing midnight counts for the day it started, including while open.
func probeMidnightLesson(t *testing.T, e *env) {
	ctx := context.Background()
	e.clock.set("2026-12-09T23:58:00")
	s := start(t, e, "text")
	e.clock.set("2026-12-10T00:04:00")
	if _, err := resolveIn(t, e, "", ForWrite); err != nil {
		t.Fatal(err)
	}
	got, err := e.s.Streak(ctx, e.user.ID)
	if err != nil || got != (domain.Streak{Current: 1, Longest: 1}) {
		t.Errorf("open midnight lesson at 00:04: %+v %v", got, err)
	}
	e.clock.set("2026-12-10T00:20:00")
	ended, err := e.s.End(ctx, e.user.ID, "", nil)
	if err != nil || ended.ID != s.Session.ID || ended.LocalDate.String() != "2026-12-09" || ended.Minutes != 22 {
		t.Errorf("ended: %+v %v", ended, err)
	}
	// 2026-12-10 23:59:59 IST: still alive; 2026-12-11 00:00:00 IST: broken.
	e.clock.set("2026-12-10T23:59:59")
	if got, _ := e.s.Streak(ctx, e.user.ID); got.Current != 1 {
		t.Errorf("23:59:59 next day: %+v", got)
	}
	e.clock.set("2026-12-11T00:00:00")
	if got, _ := e.s.Streak(ctx, e.user.ID); got.Current != 0 || got.Longest != 1 {
		t.Errorf("00:00:00 two days on: %+v", got)
	}
}

func probeClockBehind(t *testing.T, e *env) {
	s := start(t, e, "text")
	e.clock.add(-time.Hour)
	ended, err := e.s.End(context.Background(), e.user.ID, s.Session.ID.String(), nil)
	if err != nil || ended.Minutes != 0 {
		t.Errorf("clock behind start: %+v %v", ended, err)
	}
}

func probeStartAfterEnd(t *testing.T, e *env) {
	s := start(t, e, "text")
	e.clock.add(time.Minute)
	if _, err := e.s.End(context.Background(), e.user.ID, s.Session.ID.String(), nil); err != nil {
		t.Fatal(err)
	}
	e.clock.add(time.Minute)
	if again := start(t, e, "text"); again.Resumed || again.Session.ID == s.Session.ID {
		t.Errorf("start resumed a closed lesson: %+v", again)
	}
}

func probeEmptyStreak(t *testing.T, e *env) {
	if got, err := e.s.Streak(context.Background(), e.user.ID); err != nil || got != (domain.Streak{}) {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := e.s.Streak(context.Background(), uuid.New()); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("unknown user: %v", err)
	}
}
