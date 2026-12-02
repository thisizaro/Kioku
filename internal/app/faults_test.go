package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

var errInjected = errors.New("injected")

// faultyDB fails the named store method, to prove every failure reaches the caller.
type faultyDB struct {
	store.DB
	fail string
}

func (f *faultyDB) InTx(ctx context.Context, fn func(context.Context, store.Tx) error) error {
	return f.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return fn(ctx, faultyTx{tx, f.fail}) })
}

type faultyTx struct {
	store.Tx
	fail string
}

func (f faultyTx) LockUser(ctx context.Context, id uuid.UUID) (store.User, error) {
	if f.fail == "LockUser" {
		return store.User{}, errInjected
	}
	return f.Tx.LockUser(ctx, id)
}

func (f faultyTx) CreateSession(ctx context.Context, s store.Session) error {
	if f.fail == "CreateSession" {
		return errInjected
	}
	return f.Tx.CreateSession(ctx, s)
}

func (f faultyTx) LatestSession(ctx context.Context, id uuid.UUID, status string) (store.Session, error) {
	if f.fail == "LatestSession" || (f.fail == "LatestClosed" && status == store.SessionClosed) {
		return store.Session{}, errInjected
	}
	return f.Tx.LatestSession(ctx, id, status)
}

func (f faultyTx) Session(ctx context.Context, userID, id uuid.UUID) (store.Session, error) {
	if f.fail == "Session" {
		return store.Session{}, errInjected
	}
	return f.Tx.Session(ctx, userID, id)
}

func (f faultyTx) TouchSession(ctx context.Context, id uuid.UUID, at time.Time) error {
	if f.fail == "TouchSession" {
		return errInjected
	}
	return f.Tx.TouchSession(ctx, id, at)
}

func (f faultyTx) SetSessionMode(ctx context.Context, id uuid.UUID, mode string) error {
	if f.fail == "SetSessionMode" {
		return errInjected
	}
	return f.Tx.SetSessionMode(ctx, id, mode)
}

func (f faultyTx) EndSession(ctx context.Context, id uuid.UUID, status string, at time.Time, minutes int) error {
	if f.fail == "EndSession" {
		return errInjected
	}
	return f.Tx.EndSession(ctx, id, status, at, minutes)
}

func (f faultyTx) OpenSessionsIdleSince(ctx context.Context, id uuid.UUID, before time.Time) ([]store.Session, error) {
	if f.fail == "OpenSessionsIdleSince" {
		return nil, errInjected
	}
	return f.Tx.OpenSessionsIdleSince(ctx, id, before)
}

func (f faultyTx) PracticeDays(ctx context.Context, id uuid.UUID) ([]domain.Date, error) {
	if f.fail == "PracticeDays" {
		return nil, errInjected
	}
	return f.Tx.PracticeDays(ctx, id)
}

// Every step of Start, End and Streak passes a store failure on, and leaves nothing behind.
func TestStoreFailuresReachTheCaller(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		fail  string
		setup func(*Sessions, uuid.UUID) // state before the failing call
		call  func(*Sessions, uuid.UUID) error
	}{
		{"LockUser", nil, startText},
		{"OpenSessionsIdleSince", nil, startText},
		{"LatestSession", nil, startText},
		{"CreateSession", nil, startText},
		{"TouchSession", openOne, startText},
		{"SetSessionMode", openOne, func(s *Sessions, id uuid.UUID) error { _, err := s.Start(ctx, id, "voice"); return err }},
		{"EndSession", staleOne, startText},
		{"LockUser", nil, endImplicit},
		{"LatestClosed", nil, endImplicit},
		{"EndSession", nil, endImplicit},
		{"Session", openOne, func(s *Sessions, id uuid.UUID) error {
			_, err := s.End(ctx, id, uuid.NewString(), nil)
			return err
		}},
		{"LockUser", nil, streakOf},
		{"PracticeDays", nil, streakOf},
	} {
		mem := memstore.New()
		u := storetest.NewUser("a")
		if err := mem.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return tx.CreateUser(ctx, u) }); err != nil {
			t.Fatal(err)
		}
		c := c
		clk := &clockAt{}
		clk.set("2026-12-09T20:00:00")
		good := &Sessions{DB: mem, Clock: clk}
		if c.setup != nil {
			c.setup(good, u.ID)
			clk.add(time.Minute)
		}
		if c.fail == "EndSession" && c.setup != nil {
			clk.add(4 * time.Hour)
		}
		bad := &Sessions{DB: &faultyDB{DB: mem, fail: c.fail}, Clock: clk}
		if err := c.call(bad, u.ID); !errors.Is(err, errInjected) {
			t.Errorf("%s: %v", c.fail, err)
		}
	}
}

func startText(s *Sessions, id uuid.UUID) error {
	_, err := s.Start(context.Background(), id, "text")
	return err
}

func endImplicit(s *Sessions, id uuid.UUID) error {
	_, err := s.End(context.Background(), id, "", nil)
	return err
}

func streakOf(s *Sessions, id uuid.UUID) error {
	_, err := s.Streak(context.Background(), id)
	return err
}

func openOne(s *Sessions, id uuid.UUID) {
	if _, err := s.Start(context.Background(), id, "text"); err != nil {
		panic(err)
	}
}

func staleOne(s *Sessions, id uuid.UUID) { openOne(s, id) }

func TestBadStoredTimeZone(t *testing.T) {
	ctx := context.Background()
	mem := memstore.New()
	u := storetest.NewUser("a")
	u.Timezone = "Mars/Olympus"
	if err := mem.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return tx.CreateUser(ctx, u) }); err != nil {
		t.Fatal(err)
	}
	clk := &clockAt{}
	clk.set("2026-12-09T20:00:00")
	s := &Sessions{DB: mem, Clock: clk}
	if _, err := s.Start(ctx, u.ID, ""); err == nil {
		t.Error("start accepted a bad zone")
	}
	if _, err := s.Streak(ctx, u.ID); err == nil {
		t.Error("streak accepted a bad zone")
	}
}

func TestEmptyModeIsText(t *testing.T) {
	if m, err := checkMode(""); err != nil || m != "text" {
		t.Errorf("%q %v", m, err)
	}
}

func (f faultyTx) UpsertWord(ctx context.Context, w store.Word, lessonStart time.Time) (store.Word, bool, error) {
	if f.fail == "UpsertWord" {
		return store.Word{}, false, errInjected
	}
	return f.Tx.UpsertWord(ctx, w, lessonStart)
}

func (f faultyTx) CreateReviewLog(ctx context.Context, l store.ReviewLog) error {
	if f.fail == "CreateReviewLog" {
		return errInjected
	}
	return f.Tx.CreateReviewLog(ctx, l)
}

func (f faultyTx) SetSessionNotes(ctx context.Context, id uuid.UUID, n store.SessionNotes) error {
	if f.fail == "SetSessionNotes" {
		return errInjected
	}
	return f.Tx.SetSessionNotes(ctx, id, n)
}

// Savepoint keeps the fault inside nested work.
func (f faultyTx) Savepoint(ctx context.Context, fn func(store.Tx) error) error {
	return f.Tx.Savepoint(ctx, func(inner store.Tx) error { return fn(faultyTx{inner, f.fail}) })
}

func (f faultyTx) LatestClosedSession(ctx context.Context, id uuid.UUID) (store.Session, error) {
	if f.fail == "LatestClosed" {
		return store.Session{}, errInjected
	}
	return f.Tx.LatestClosedSession(ctx, id)
}
