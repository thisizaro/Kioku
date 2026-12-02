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

// clockAt is a clock the test moves.
type clockAt struct {
	mu sync.Mutex
	t  time.Time
}

func (c *clockAt) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clockAt) set(s string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = ist(s)
}

func (c *clockAt) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

func ist(s string) time.Time {
	t, err := time.Parse(time.RFC3339, s+"+05:30")
	if err != nil {
		panic(err)
	}
	return t.UTC()
}

type env struct {
	db    store.DB
	clock *clockAt
	user  store.User
	s     *Sessions
}

// sessionSuite runs against any store, so the Postgres run catches what the fake cannot.
func sessionSuite(t *testing.T, open func(*testing.T) store.DB) {
	setup := func(t *testing.T) *env {
		e := &env{db: open(t), clock: &clockAt{}, user: storetest.NewUser("a")}
		e.clock.set("2026-12-09T20:00:00")
		if err := e.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error { return tx.CreateUser(ctx, e.user) }); err != nil {
			t.Fatal(err)
		}
		e.s = &Sessions{DB: e.db, Clock: e.clock}
		return e
	}
	for name, f := range map[string]func(*testing.T, *env){
		"start and resume":  startAndResume,
		"auto close":        autoClose,
		"local date":        localDate,
		"concurrent starts": concurrentStarts,
		"resolve":           resolve,
		"end session retry": endRetry,
		"close":             closeRules,
		"streak":            streak,
		"unknown user":      unknownUser,
		"invalid mode":      invalidMode,
	} {
		t.Run(name, func(t *testing.T) { f(t, setup(t)) })
	}
}

func TestSessions(t *testing.T) {
	sessionSuite(t, func(*testing.T) store.DB { return memstore.New() })
}

func start(t *testing.T, e *env, mode string) Started {
	t.Helper()
	got, err := e.s.Start(context.Background(), e.user.ID, mode)
	if err != nil {
		t.Fatal(err)
	}
	return got
}

func get(t *testing.T, e *env, id uuid.UUID) store.Session {
	t.Helper()
	var s store.Session
	err := e.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		var err error
		s, err = tx.Session(ctx, e.user.ID, id)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func startAndResume(t *testing.T, e *env) {
	first := start(t, e, "text")
	if first.Resumed || first.Session.Status != store.SessionOpen {
		t.Fatalf("%+v", first)
	}
	e.clock.add(90 * time.Minute)
	again := start(t, e, "voice")
	if !again.Resumed || again.Session.ID != first.Session.ID || again.Session.Mode != "mixed" {
		t.Errorf("at 90 minutes: %+v", again)
	}
	e.clock.add(90*time.Minute + time.Second)
	later := start(t, e, "voice")
	if later.Resumed || later.Session.ID == first.Session.ID {
		t.Errorf("after 90 minutes and a second: %+v", later)
	}
}

func autoClose(t *testing.T, e *env) {
	first := start(t, e, "text")
	e.clock.add(3 * time.Hour)
	if s, err := resolveIn(t, e, "", ForWrite); err != nil || s.ID != first.Session.ID {
		t.Errorf("a write at exactly 3 hours idle opened a new lesson: %+v %v", s, err)
	}
	e.clock.add(3*time.Hour + time.Second)
	if s, err := resolveIn(t, e, "", ForWrite); err != nil || s.ID == first.Session.ID {
		t.Errorf("a write after 3 hours and a second reused the lesson: %+v %v", s, err)
	}
	for _, s := range []store.Session{get(t, e, first.Session.ID)} {
		if s.Status != store.SessionAutoClosed || !s.EndedAt.Equal(s.LastActivityAt) || s.Minutes != 120 {
			t.Errorf("%+v", s)
		}
	}
}

func localDate(t *testing.T, e *env) {
	e.clock.set("2026-12-09T23:50:00")
	before := start(t, e, "text")
	e.clock.set("2026-12-10T00:10:00") // resumed: the lesson keeps the day it started
	if s := start(t, e, "text"); !s.Resumed || s.Session.LocalDate.String() != "2026-12-09" {
		t.Errorf("%+v", s)
	}
	if before.Session.LocalDate.String() != "2026-12-09" {
		t.Errorf("%+v", before)
	}
	e.clock.set("2026-12-10T05:00:00")
	if s := start(t, e, "text"); s.Session.LocalDate.String() != "2026-12-10" {
		t.Errorf("new lesson after midnight IST: %+v", s)
	}
}

func concurrentStarts(t *testing.T, e *env) {
	var wg sync.WaitGroup
	ids := make(chan uuid.UUID, 8)
	for range 8 {
		wg.Go(func() {
			s, err := e.s.Start(context.Background(), e.user.ID, "text")
			if err != nil {
				t.Error(err)
				return
			}
			ids <- s.Session.ID
		})
	}
	wg.Wait()
	close(ids)
	seen := map[uuid.UUID]bool{}
	for id := range ids {
		seen[id] = true
	}
	if len(seen) != 1 {
		t.Errorf("%d sessions opened", len(seen))
	}
}

func resolveIn(t *testing.T, e *env, id string, p Purpose) (store.Session, error) {
	t.Helper()
	var s store.Session
	err := e.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		var err error
		s, err = e.s.Resolve(ctx, tx, e.user, id, p)
		return err
	})
	return s, err
}

func resolve(t *testing.T, e *env) {
	implicit, err := resolveIn(t, e, "", ForWrite)
	if err != nil || implicit.Status != store.SessionOpen {
		t.Fatalf("implicit start: %+v %v", implicit, err)
	}
	e.clock.add(3 * time.Hour)
	if s, err := resolveIn(t, e, "", ForWrite); err != nil || s.ID != implicit.ID || !s.LastActivityAt.Equal(e.clock.Now()) {
		t.Errorf("within 3 hours: %+v %v", s, err)
	}
	if s, err := resolveIn(t, e, implicit.ID.String(), ForWrite); err != nil || s.ID != implicit.ID {
		t.Errorf("by id: %+v %v", s, err)
	}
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
	for _, id := range []string{foreign.ID.String(), "not-a-uuid", uuid.NewString()} {
		_, err := resolveIn(t, e, id, ForWrite)
		var k *domain.KiokuError
		if !errors.As(err, &k) || k.Field != "session_id" {
			t.Errorf("%s: %v", id, err)
		}
	}
	closed, err := e.s.End(context.Background(), e.user.ID, implicit.ID.String(), nil)
	if err != nil {
		t.Fatal(err)
	}
	e.clock.add(5 * time.Hour)
	if s, err := resolveIn(t, e, closed.ID.String(), ForWrite); err != nil || s.ID != closed.ID || s.Status != store.SessionClosed {
		t.Errorf("late write to a closed session: %+v %v", s, err)
	}
}

func endRetry(t *testing.T, e *env) {
	first, err := e.s.End(context.Background(), e.user.ID, "", nil)
	if err != nil || first.Status != store.SessionClosed {
		t.Fatalf("%+v %v", first, err)
	}
	e.clock.add(10 * time.Minute)
	if again, err := e.s.End(context.Background(), e.user.ID, "", nil); err != nil || again.ID != first.ID {
		t.Errorf("retry within 10 minutes: %+v %v", again, err)
	}
	e.clock.add(time.Second)
	if third, err := e.s.End(context.Background(), e.user.ID, "", nil); err != nil || third.ID == first.ID {
		t.Errorf("after 10 minutes: %+v %v", third, err)
	}
}

func closeRules(t *testing.T, e *env) {
	ctx := context.Background()
	s := start(t, e, "text")
	e.clock.add(30*time.Minute + time.Second)
	closed, err := e.s.End(ctx, e.user.ID, s.Session.ID.String(), nil)
	if err != nil || closed.Minutes != 31 || !closed.EndedAt.Equal(e.clock.Now()) {
		t.Errorf("wall clock minutes round up: %+v %v", closed, err)
	}
	e.clock.add(time.Hour)
	given := 12
	again, err := e.s.End(ctx, e.user.ID, s.Session.ID.String(), &given)
	if err != nil || again.Minutes != 12 || !again.EndedAt.Equal(closed.EndedAt) {
		t.Errorf("second end keeps the end time, takes given minutes: %+v %v", again, err)
	}
	long := start(t, e, "text")
	e.clock.add(150 * time.Minute)
	if s, err := e.s.End(ctx, e.user.ID, long.Session.ID.String(), nil); err != nil || s.Minutes != 120 {
		t.Errorf("cap at 120: %+v %v", s, err)
	}
	abandoned := start(t, e, "text")
	e.clock.add(20 * time.Minute)
	if _, err := resolveIn(t, e, abandoned.Session.ID.String(), ForWrite); err != nil {
		t.Fatal(err)
	}
	e.clock.add(4 * time.Hour)
	start(t, e, "text") // auto-closes the abandoned one
	auto := get(t, e, abandoned.Session.ID)
	if auto.Status != store.SessionAutoClosed || auto.Minutes != 20 {
		t.Fatalf("auto-closed: %+v", auto)
	}
	if s, err := e.s.End(ctx, e.user.ID, abandoned.Session.ID.String(), nil); err != nil || s.Status != store.SessionClosed || s.Minutes != 20 || !s.EndedAt.Equal(auto.EndedAt) {
		t.Errorf("auto-closed to closed keeps its times: %+v %v", s, err)
	}
	for _, bad := range []int{0, 241} {
		if _, err := e.s.End(ctx, e.user.ID, "", &bad); err == nil {
			t.Errorf("minutes %d accepted", bad)
		}
	}
}

func streak(t *testing.T, e *env) {
	ctx := context.Background()
	for _, day := range []string{"2026-12-07T19:00:00", "2026-12-08T19:00:00"} {
		e.clock.set(day)
		s := start(t, e, "text")
		e.clock.add(6 * time.Minute)
		if _, err := e.s.End(ctx, e.user.ID, s.Session.ID.String(), nil); err != nil {
			t.Fatal(err)
		}
	}
	e.clock.set("2026-12-09T20:00:00")
	if got, err := e.s.Streak(ctx, e.user.ID); err != nil || got != (domain.Streak{Current: 2, Longest: 2}) {
		t.Errorf("alive until midnight: %+v %v", got, err)
	}
	e.clock.set("2026-12-10T00:00:01")
	if got, err := e.s.Streak(ctx, e.user.ID); err != nil || got.Current != 0 || got.Longest != 2 {
		t.Errorf("broken: %+v %v", got, err)
	}
	short := start(t, e, "text")
	e.clock.add(3 * time.Minute)
	if _, err := e.s.End(ctx, e.user.ID, short.Session.ID.String(), nil); err != nil {
		t.Fatal(err)
	}
	if got, _ := e.s.Streak(ctx, e.user.ID); got.PracticedToday {
		t.Error("3 minutes counted as practice")
	}
}

func unknownUser(t *testing.T, e *env) {
	if _, err := e.s.Start(context.Background(), uuid.New(), "text"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("%v", err)
	}
}

func invalidMode(t *testing.T, e *env) {
	_, err := e.s.Start(context.Background(), e.user.ID, "telepathy")
	var k *domain.KiokuError
	if !errors.As(err, &k) || k.Field != "mode" {
		t.Errorf("%v", err)
	}
}
