// Package storetest is the contract every store implementation must meet. The in-memory fake
// and Postgres run the same tests, so the fake cannot drift from the real behaviour.
package storetest

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
)

var at = time.Date(2026, 12, 8, 18, 20, 0, 123456000, time.UTC)

// NewUser returns a valid user with a fresh id.
func NewUser(name string) store.User {
	return store.User{ID: uuid.New(), DisplayName: name, Timezone: "Asia/Kolkata", CreatedAt: at}
}

// Run checks one implementation. open returns a migrated, usable store.
func Run(t *testing.T, open func(t *testing.T) store.DB) {
	for name, f := range map[string]func(*testing.T, store.DB){
		"round trip":                        roundTrip,
		"unknown user":                      unknownUser,
		"duplicate user":                    duplicateUser,
		"rollback":                          rollback,
		"rollback on panic":                 rollbackOnPanic,
		"savepoint rollback":                savepointRollback,
		"savepoint keeps":                   savepointKeeps,
		"constraint in savepoint":           constraintInSavepoint,
		"writes serialise":                  writesSerialise,
		"swallowed duplicate":               swallowedDuplicate,
		"cancelled inside":                  cancelledInside,
		"swallowed duplicate in savepoint":  swallowedInSavepoint,
		"panic in savepoint":                panicInSavepoint,
		"cancelled statement":               cancelledStatement,
		"tx used after its end":             usedAfterEnd,
		"microseconds":                      microseconds,
		"tokens":                            tokens,
		"token touch":                       tokenTouch,
		"token needs its user":              tokenNeedsUser,
		"duplicate token hash":              duplicateTokenHash,
		"profile":                           profile,
		"sessions":                          sessions,
		"session belongs to its user":       sessionScope,
		"idle sessions":                     idleSessions,
		"practice days":                     practiceDays,
		"updates of unknown rows":           unknownUpdates,
		"word upsert":                       wordUpsert,
		"word needs its user":               wordNeedsUser,
		"cards and reviews":                 cardsAndReviews,
		"search":                            search,
		"practice day by reviews and words": practiceByWork,
		"profile defaults":                  profileDefaults,
		"session notes":                     sessionNotes,
		"due cards":                         dueCards,
		"stats":                             stats,
		"latest closed by end time":         latestClosed,
		"mistakes":                          mistakes,
		"profile and user updates":          profileUpdates,
		"plans":                             plans,
		"progress tallies":                  tallies,
		"dashboard lists":                   dashboardLists,
		"cancelled context":                 cancelledContext,
	} {
		t.Run(name, func(t *testing.T) { f(t, open(t)) })
	}
}

func inTx(t *testing.T, db store.DB, f func(context.Context, store.Tx) error) {
	t.Helper()
	if err := db.InTx(context.Background(), f); err != nil {
		t.Fatal(err)
	}
}

func exists(t *testing.T, db store.DB, id uuid.UUID) bool {
	t.Helper()
	var found bool
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		_, err := tx.LockUser(ctx, id)
		found = err == nil
		if errors.Is(err, store.ErrNotFound) {
			return nil
		}
		return err
	})
	return found
}

func create(u store.User) func(context.Context, store.Tx) error {
	return func(ctx context.Context, tx store.Tx) error { return tx.CreateUser(ctx, u) }
}

func roundTrip(t *testing.T, db store.DB) {
	want := NewUser("アラニャ 記憶 ' \" \\")
	inTx(t, db, create(want))
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, err := tx.LockUser(ctx, want.ID)
		if err != nil {
			return err
		}
		if !got.CreatedAt.Equal(want.CreatedAt) || got.CreatedAt.Location() != time.UTC {
			t.Errorf("created_at %v, want %v", got.CreatedAt, want.CreatedAt)
		}
		got.CreatedAt = want.CreatedAt
		if got != want {
			t.Errorf("got %+v, want %+v", got, want)
		}
		return nil
	})
}

func unknownUser(t *testing.T, db store.DB) {
	err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		got, err := tx.LockUser(ctx, uuid.New())
		if got != (store.User{}) {
			t.Errorf("got %+v", got)
		}
		return err
	})
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func duplicateUser(t *testing.T, db store.DB) {
	u := NewUser("a")
	inTx(t, db, create(u))
	if err := db.InTx(context.Background(), create(u)); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("err = %v", err)
	}
}

var errBoom = errors.New("boom")

func rollback(t *testing.T, db store.DB) {
	u := NewUser("a")
	err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		return errBoom
	})
	if !errors.Is(err, errBoom) || exists(t, db, u.ID) {
		t.Errorf("err %v, user kept %v", err, exists(t, db, u.ID))
	}
}

func rollbackOnPanic(t *testing.T, db store.DB) {
	u := NewUser("a")
	func() {
		defer func() {
			if recover() == nil {
				t.Error("panic was swallowed")
			}
		}()
		_ = db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
			if err := tx.CreateUser(ctx, u); err != nil {
				return err
			}
			panic("boom")
		})
	}()
	if exists(t, db, u.ID) {
		t.Error("user kept after a panic")
	}
}

func savepointRollback(t *testing.T, db store.DB) {
	before, inside, after := NewUser("before"), NewUser("inside"), NewUser("after")
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, before); err != nil {
			return err
		}
		err := tx.Savepoint(ctx, func(tx store.Tx) error {
			if err := tx.CreateUser(ctx, inside); err != nil {
				return err
			}
			return errBoom
		})
		if !errors.Is(err, errBoom) {
			t.Errorf("savepoint err = %v", err)
		}
		return tx.CreateUser(ctx, after)
	})
	if !exists(t, db, before.ID) || exists(t, db, inside.ID) || !exists(t, db, after.ID) {
		t.Error("only the work inside the savepoint should be undone")
	}
}

func savepointKeeps(t *testing.T, db store.DB) {
	u, v := NewUser("kept"), NewUser("outer rollback")
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		return tx.Savepoint(ctx, func(tx store.Tx) error { return tx.CreateUser(ctx, u) })
	})
	_ = db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		if err := tx.Savepoint(ctx, func(tx store.Tx) error { return tx.CreateUser(ctx, v) }); err != nil {
			return err
		}
		return errBoom
	})
	if !exists(t, db, u.ID) || exists(t, db, v.ID) {
		t.Error("a released savepoint belongs to its transaction")
	}
}

func constraintInSavepoint(t *testing.T, db store.DB) {
	u, v := NewUser("a"), NewUser("b")
	inTx(t, db, create(u))
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		err := tx.Savepoint(ctx, func(tx store.Tx) error { return tx.CreateUser(ctx, u) })
		if !errors.Is(err, store.ErrDuplicate) {
			t.Errorf("err = %v", err)
		}
		return tx.CreateUser(ctx, v)
	})
	if !exists(t, db, v.ID) {
		t.Error("the transaction must go on after a duplicate inside a savepoint")
	}
}

// writesSerialise proves LockUser blocks a second transaction of the same learner.
func writesSerialise(t *testing.T, db store.DB) {
	u := NewUser("a")
	inTx(t, db, create(u))
	locked, release, second := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	first := make(chan error, 1)
	lock := func(ctx context.Context, tx store.Tx) error {
		_, err := tx.LockUser(ctx, u.ID)
		return err
	}
	go func() {
		first <- db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
			err := lock(ctx, tx)
			close(locked)
			<-release
			return err
		})
	}()
	<-locked
	go func() { second <- db.InTx(context.Background(), lock) }()
	select {
	case err := <-second:
		t.Errorf("the second transaction did not wait (err %v)", err)
		second <- err
	case <-time.After(150 * time.Millisecond):
	}
	close(release)
	for _, c := range []chan error{first, second} {
		if err := <-c; err != nil {
			t.Error(err)
		}
	}
}

func cancelledContext(t *testing.T, db store.DB) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := db.InTx(ctx, create(NewUser("a"))); !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v", err)
	}
}

// A failed statement ends its transaction unless it ran inside a savepoint.
func swallowedDuplicate(t *testing.T, db store.DB) {
	u, v := NewUser("a"), NewUser("b")
	inTx(t, db, create(u))
	err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		_ = tx.CreateUser(ctx, u)
		if err := tx.CreateUser(ctx, v); err == nil {
			t.Error("a write succeeded in a failed transaction")
		}
		if _, err := tx.LockUser(ctx, u.ID); err == nil {
			t.Error("a read succeeded in a failed transaction")
		}
		return nil
	})
	if err == nil || exists(t, db, v.ID) {
		t.Errorf("err %v", err)
	}
}

func cancelledInside(t *testing.T, db store.DB) {
	u := NewUser("a")
	ctx, cancel := context.WithCancel(context.Background())
	err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		cancel()
		return nil
	})
	if !errors.Is(err, context.Canceled) || exists(t, db, u.ID) {
		t.Errorf("err %v", err)
	}
}

// A failure inside a savepoint undoes only its own work, even if the code inside ignored it.
func swallowedInSavepoint(t *testing.T, db store.DB) {
	u, inside, after := NewUser("a"), NewUser("inside"), NewUser("after")
	inTx(t, db, create(u))
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		err := tx.Savepoint(ctx, func(tx store.Tx) error {
			if err := tx.CreateUser(ctx, inside); err != nil {
				return err
			}
			_ = tx.CreateUser(ctx, u)
			return nil
		})
		if err == nil {
			t.Error("the savepoint hid a failed statement")
		}
		return tx.CreateUser(ctx, after)
	})
	if exists(t, db, inside.ID) || !exists(t, db, after.ID) {
		t.Error("only the work inside the savepoint should be undone")
	}
}

func panicInSavepoint(t *testing.T, db store.DB) {
	inside, after := NewUser("inside"), NewUser("after")
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		func() {
			defer func() {
				if recover() == nil {
					t.Error("panic was swallowed")
				}
			}()
			_ = tx.Savepoint(ctx, func(tx store.Tx) error {
				if err := tx.CreateUser(ctx, inside); err != nil {
					return err
				}
				panic("boom")
			})
		}()
		return tx.CreateUser(ctx, after)
	})
	if exists(t, db, inside.ID) || !exists(t, db, after.ID) {
		t.Error("only the work inside the savepoint should be undone")
	}
}

func cancelledStatement(t *testing.T, db store.DB) {
	u := NewUser("a")
	err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		dead, cancel := context.WithCancel(ctx)
		cancel()
		return tx.CreateUser(dead, u)
	})
	if !errors.Is(err, context.Canceled) || exists(t, db, u.ID) {
		t.Errorf("err %v", err)
	}
}

func usedAfterEnd(t *testing.T, db store.DB) {
	var kept, inner store.Tx
	u, v := NewUser("a"), NewUser("b")
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		kept = tx
		if err := tx.Savepoint(ctx, func(tx store.Tx) error { inner = tx; return nil }); err != nil {
			return err
		}
		if err := inner.CreateUser(ctx, u); err == nil {
			t.Error("a finished savepoint accepted a write")
		}
		return nil
	})
	if err := kept.CreateUser(context.Background(), v); err == nil {
		t.Error("a finished transaction accepted a write")
	}
	if exists(t, db, u.ID) || exists(t, db, v.ID) {
		t.Error("a write was kept")
	}
}

func microseconds(t *testing.T, db store.DB) {
	u := NewUser("a")
	u.CreatedAt = u.CreatedAt.Add(789 * time.Nanosecond)
	inTx(t, db, create(u))
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, err := tx.LockUser(ctx, u.ID)
		if !got.CreatedAt.Equal(at) {
			t.Errorf("created_at %v", got.CreatedAt)
		}
		return err
	})
}

// NewToken returns a valid token row for the user.
func NewToken(userID uuid.UUID, label, hash string) store.Token {
	return store.Token{ID: uuid.New(), UserID: userID, Label: label, Hash: hash, CreatedAt: at}
}

func tokenByHash(t *testing.T, db store.DB, hash string) (store.Token, error) {
	t.Helper()
	var got store.Token
	err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		var err error
		got, err = tx.TokenByHash(ctx, hash)
		return err
	})
	return got, err
}

func tokens(t *testing.T, db store.DB) {
	u, other := NewUser("a"), NewUser("b")
	a, b := NewToken(u.ID, "claude-connector", "h-a"), NewToken(u.ID, "dashboard", "h-b")
	c := NewToken(other.ID, "claude-connector", "h-c")
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		for _, x := range []store.User{u, other} {
			if err := tx.CreateUser(ctx, x); err != nil {
				return err
			}
		}
		for _, x := range []store.Token{a, b, c} {
			if err := tx.CreateToken(ctx, x); err != nil {
				return err
			}
		}
		return nil
	})
	if got, err := tokenByHash(t, db, "h-a"); err != nil || got != a {
		t.Errorf("got %+v %v, want %+v", got, err, a)
	}
	if _, err := tokenByHash(t, db, "nope"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
	revokedAt := at.Add(time.Hour)
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		for want, label := range map[int]string{1: "claude-connector", 0: "nothing"} {
			n, err := tx.RevokeTokens(ctx, u.ID, label, revokedAt)
			if err != nil || n != want {
				t.Errorf("%s: revoked %d, %v", label, n, err)
			}
		}
		n, err := tx.RevokeTokens(ctx, u.ID, "claude-connector", revokedAt.Add(time.Hour))
		if err != nil || n != 0 {
			t.Errorf("revoked again: %d %v", n, err)
		}
		return nil
	})
	for hash, want := range map[string]time.Time{"h-a": revokedAt, "h-b": {}, "h-c": {}} {
		if got, err := tokenByHash(t, db, hash); err != nil || !got.RevokedAt.Equal(want) {
			t.Errorf("%s: revoked at %v, want %v (%v)", hash, got.RevokedAt, want, err)
		}
	}
}

func tokenTouch(t *testing.T, db store.DB) {
	u := NewUser("a")
	tok := NewToken(u.ID, "claude-connector", "h")
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		return tx.CreateToken(ctx, tok)
	})
	for _, c := range []struct {
		at   time.Time
		want time.Time
	}{
		{at.Add(time.Hour), at.Add(time.Hour)},
		{at.Add(time.Hour + 30*time.Second), at.Add(time.Hour)},
		{at.Add(time.Hour + time.Minute), at.Add(time.Hour + time.Minute)},
		{at, at.Add(time.Hour + time.Minute)},
	} {
		inTx(t, db, func(ctx context.Context, tx store.Tx) error { return tx.TouchToken(ctx, tok.ID, c.at, time.Minute) })
		if got, _ := tokenByHash(t, db, "h"); !got.LastUsedAt.Equal(c.want) {
			t.Errorf("after touch at %v: %v, want %v", c.at, got.LastUsedAt, c.want)
		}
	}
}

func tokenNeedsUser(t *testing.T, db store.DB) {
	err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.CreateToken(ctx, NewToken(uuid.New(), "x", "h"))
	})
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("err = %v", err)
	}
}

func duplicateTokenHash(t *testing.T, db store.DB) {
	u := NewUser("a")
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		return tx.CreateToken(ctx, NewToken(u.ID, "x", "same"))
	})
	err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.CreateToken(ctx, NewToken(u.ID, "y", "same"))
	})
	if !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("err = %v", err)
	}
}

func profile(t *testing.T, db store.DB) {
	u := NewUser("a")
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		return tx.CreateProfile(ctx, u.ID)
	})
	for name, id := range map[string]uuid.UUID{"twice": u.ID, "no user": uuid.New()} {
		want := map[string]error{"twice": store.ErrDuplicate, "no user": store.ErrNotFound}[name]
		err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error { return tx.CreateProfile(ctx, id) })
		if !errors.Is(err, want) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

// NewSession returns an open session that started at start.
func NewSession(userID uuid.UUID, start time.Time, day domain.Date) store.Session {
	return store.Session{ID: uuid.New(), UserID: userID, Status: store.SessionOpen, Mode: "text",
		StartedAt: start, LastActivityAt: start, LocalDate: day}
}

var day = domain.Date{Year: 2026, Month: time.December, Day: 9}

func withUser(t *testing.T, db store.DB) store.User {
	t.Helper()
	u := NewUser("a")
	inTx(t, db, create(u))
	return u
}

func sessions(t *testing.T, db store.DB) {
	u := withUser(t, db)
	old, recent := NewSession(u.ID, at, day), NewSession(u.ID, at.Add(time.Hour), day)
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		for _, s := range []store.Session{old, recent} {
			if err := tx.CreateSession(ctx, s); err != nil {
				return err
			}
		}
		if err := tx.TouchSession(ctx, old.ID, at.Add(2*time.Hour)); err != nil {
			return err
		}
		return tx.SetSessionMode(ctx, old.ID, "voice")
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, err := tx.LatestSession(ctx, u.ID, store.SessionOpen)
		if err != nil {
			return err
		}
		want := old
		want.LastActivityAt, want.Mode = at.Add(2*time.Hour), "voice"
		if got != want {
			t.Errorf("latest open %+v, want %+v", got, want)
		}
		return tx.EndSession(ctx, old.ID, store.SessionClosed, at.Add(3*time.Hour), 42)
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, err := tx.Session(ctx, u.ID, old.ID)
		if err != nil {
			return err
		}
		if got.Status != store.SessionClosed || !got.EndedAt.Equal(at.Add(3*time.Hour)) || got.Minutes != 42 {
			t.Errorf("closed %+v", got)
		}
		if open, err := tx.LatestSession(ctx, u.ID, store.SessionOpen); err != nil || open.ID != recent.ID {
			t.Errorf("latest open after closing: %+v %v", open, err)
		}
		if _, err := tx.LatestSession(ctx, u.ID, store.SessionAutoClosed); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("auto-closed: %v", err)
		}
		return nil
	})
}

func sessionScope(t *testing.T, db store.DB) {
	a, b := withUser(t, db), withUser(t, db)
	s := NewSession(a.ID, at, day)
	inTx(t, db, func(ctx context.Context, tx store.Tx) error { return tx.CreateSession(ctx, s) })
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.Session(ctx, b.ID, s.ID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("another user's session: %v", err)
		}
		if _, err := tx.LatestSession(ctx, b.ID, store.SessionOpen); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("another user's latest: %v", err)
		}
		return nil
	})
	err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.CreateSession(ctx, NewSession(uuid.New(), at, day))
	})
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("session without a user: %v", err)
	}
}

func idleSessions(t *testing.T, db store.DB) {
	u, other := withUser(t, db), withUser(t, db)
	idle, active, closed, foreign := NewSession(u.ID, at, day), NewSession(u.ID, at, day), NewSession(u.ID, at, day), NewSession(other.ID, at, day)
	active.LastActivityAt = at.Add(4 * time.Hour)
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		for _, s := range []store.Session{idle, active, closed, foreign} {
			if err := tx.CreateSession(ctx, s); err != nil {
				return err
			}
		}
		return tx.EndSession(ctx, closed.ID, store.SessionClosed, at.Add(time.Hour), 60)
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, err := tx.OpenSessionsIdleSince(ctx, u.ID, at.Add(3*time.Hour))
		if err != nil {
			return err
		}
		if len(got) != 1 || got[0].ID != idle.ID {
			t.Errorf("got %+v", got)
		}
		return nil
	})
}

func practiceDays(t *testing.T, db store.DB) {
	u := withUser(t, db)
	d := func(n int) domain.Date { return day.AddDays(n) }
	type c struct {
		day     domain.Date
		status  string
		minutes int
		active  time.Duration // open sessions: time since start
	}
	cases := []c{
		{d(-3), store.SessionClosed, 5, 0},      // counts: 5 minutes
		{d(-2), store.SessionClosed, 4, 0},      // too short
		{d(-2), store.SessionAutoClosed, 30, 0}, // counts, same day once
		{d(-1), store.SessionAutoClosed, 3, 0},  // too short
		{d(0), store.SessionOpen, 0, 6 * time.Minute},
		{d(1), store.SessionOpen, 0, 2 * time.Minute},
	}
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		for _, x := range cases {
			s := NewSession(u.ID, at, x.day)
			s.LastActivityAt = at.Add(x.active)
			if err := tx.CreateSession(ctx, s); err != nil {
				return err
			}
			if x.status != store.SessionOpen {
				if err := tx.EndSession(ctx, s.ID, x.status, at.Add(time.Hour), x.minutes); err != nil {
					return err
				}
			}
		}
		return nil
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, err := tx.PracticeDays(ctx, u.ID)
		if err != nil {
			return err
		}
		want := []domain.Date{d(-3), d(-2), d(0)}
		if !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
		return nil
	})
}

// An update that matches no row is not an error, in either store.
func unknownUpdates(t *testing.T, db store.DB) {
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		id := uuid.New()
		for name, err := range map[string]error{
			"touch token":   tx.TouchToken(ctx, id, at, time.Minute),
			"touch session": tx.TouchSession(ctx, id, at),
			"session mode":  tx.SetSessionMode(ctx, id, "voice"),
			"end session":   tx.EndSession(ctx, id, store.SessionClosed, at, 1),
		} {
			if err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		return nil
	})
}

// NewWord returns a word for the user, with the normalised fields set to the given key.
func NewWord(userID uuid.UUID, key, meaning string, session uuid.UUID) store.Word {
	return store.Word{ID: uuid.New(), UserID: userID, Surface: key, SurfaceNorm: key, Reading: key, ReadingNorm: key,
		Meaning: meaning, Source: "conversation", Encounters: 1, FirstSessionID: session, CreatedAt: at, UpdatedAt: at, Tags: []string{}}
}

func withSession(t *testing.T, db store.DB, u store.User, start time.Time) store.Session {
	t.Helper()
	s := NewSession(u.ID, start, day)
	inTx(t, db, func(ctx context.Context, tx store.Tx) error { return tx.CreateSession(ctx, s) })
	return s
}

func upsert(t *testing.T, db store.DB, w store.Word, lessonStart time.Time) (store.Word, bool) {
	t.Helper()
	var got store.Word
	var inserted bool
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		var err error
		got, inserted, err = tx.UpsertWord(ctx, w, lessonStart)
		return err
	})
	return got, inserted
}

func wordUpsert(t *testing.T, db store.DB) {
	u := withUser(t, db)
	s1, s2 := withSession(t, db, u, at), withSession(t, db, u, at.Add(24*time.Hour))
	w := NewWord(u.ID, "探す", "to look for", s1.ID)
	w.Tags = []string{"verb", "ナルト"}
	got, inserted := upsert(t, db, w, s1.StartedAt)
	if !inserted || got.ID != w.ID || got.Encounters != 1 || !slices.Equal(got.Tags, w.Tags) || got.ExampleJA != "" {
		t.Fatalf("insert: %+v %v", got, inserted)
	}
	same := NewWord(u.ID, "探す", "another meaning", s1.ID)
	same.ExampleJA, same.UpdatedAt = "鍵を探す。", at.Add(time.Minute)
	got, inserted = upsert(t, db, same, s1.StartedAt)
	if inserted || got.ID != w.ID || got.Encounters != 1 || got.Meaning != "to look for" || got.ExampleJA != "鍵を探す。" {
		t.Errorf("same lesson again: %+v %v", got, inserted)
	}
	later := NewWord(u.ID, "探す", "x", s2.ID)
	later.ExampleJA, later.PartOfSpeech, later.UpdatedAt = "other", "verb", s2.StartedAt.Add(time.Minute)
	got, _ = upsert(t, db, later, s2.StartedAt)
	if got.Encounters != 2 || got.ExampleJA != "鍵を探す。" || got.PartOfSpeech != "verb" {
		t.Errorf("next lesson: %+v", got)
	}
	later.UpdatedAt = later.UpdatedAt.Add(time.Minute)
	if got, _ = upsert(t, db, later, s2.StartedAt); got.Encounters != 2 {
		t.Errorf("repeat in the next lesson: %d", got.Encounters)
	}
}

func wordNeedsUser(t *testing.T, db store.DB) {
	err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		_, _, err := tx.UpsertWord(ctx, NewWord(uuid.New(), "x", "x", uuid.Nil), at)
		return err
	})
	if !errors.Is(err, store.ErrNotFound) {
		t.Errorf("%v", err)
	}
}

func cardsAndReviews(t *testing.T, db store.DB) {
	u, other := withUser(t, db), withUser(t, db)
	s := withSession(t, db, u, at)
	w, _ := upsert(t, db, NewWord(u.ID, "探す", "to look for", s.ID), at)
	card := store.Card{ID: uuid.New(), UserID: u.ID, WordID: w.ID, Due: at.Add(24 * time.Hour)}
	inTx(t, db, func(ctx context.Context, tx store.Tx) error { return tx.CreateCard(ctx, card) })
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, err := tx.WordCard(ctx, u.ID, "探す")
		if err != nil {
			return err
		}
		if got.Card != card || got.Word.ID != w.ID {
			t.Errorf("got %+v", got)
		}
		if _, err := tx.WordCard(ctx, other.ID, "探す"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("another user's word: %v", err)
		}
		if r, err := tx.LastResults(ctx, []uuid.UUID{card.ID}); err != nil || len(r) != 0 {
			t.Errorf("before any review: %v %v", r, err)
		}
		card.Due, card.Stability, card.ScheduledDays, card.Reps, card.State, card.LastReview = at.Add(72*time.Hour), 2.3, 3, 1, 2, at
		if err := tx.UpdateCard(ctx, card); err != nil {
			return err
		}
		log := store.ReviewLog{ID: uuid.New(), UserID: u.ID, CardID: card.ID, SessionID: s.ID, Result: "recalled",
			Mode: "production", Rating: 3, ReviewedAt: at, State: 2, Due: card.Due, Stability: 2.3, ScheduledDays: 3}
		if err := tx.CreateReviewLog(ctx, log); err != nil {
			return err
		}
		again := log
		again.ID, again.Result = uuid.New(), "failed"
		err = tx.Savepoint(ctx, func(tx store.Tx) error { return tx.CreateReviewLog(ctx, again) })
		if !errors.Is(err, store.ErrDuplicate) {
			t.Errorf("second review in the session: %v", err)
		}
		if r, err := tx.LastResults(ctx, []uuid.UUID{card.ID, uuid.New()}); err != nil || len(r) != 1 || r[card.ID] != "recalled" {
			t.Errorf("last results %v %v", r, err)
		}
		return nil
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, err := tx.WordCard(ctx, u.ID, "探す")
		if err != nil || got.Card != card {
			t.Errorf("after update %+v %v", got.Card, err)
		}
		return nil
	})
}

func search(t *testing.T, db store.DB) {
	u, other := withUser(t, db), withUser(t, db)
	s := withSession(t, db, u, at)
	words := []store.Word{
		NewWord(u.ID, "食べる", "to eat", s.ID),
		NewWord(u.ID, "食べ物", "food, something to eat", s.ID),
		NewWord(u.ID, "百%", "100% sure_x", s.ID),
		NewWord(u.ID, "探す", "to look for", s.ID),
	}
	words[0].ReadingNorm, words[1].ReadingNorm = "たべる", "たべもの"
	for _, w := range append(words, NewWord(other.ID, "食べる", "to eat", uuid.Nil)) {
		if w.UserID == other.ID {
			inTx(t, db, func(ctx context.Context, tx store.Tx) error {
				_, _, err := tx.UpsertWord(ctx, w, at)
				return err
			})
			continue
		}
		got, _ := upsert(t, db, w, at)
		inTx(t, db, func(ctx context.Context, tx store.Tx) error {
			return tx.CreateCard(ctx, store.Card{ID: uuid.New(), UserID: u.ID, WordID: got.ID, Due: at})
		})
	}
	find := func(q store.WordQuery, limit int) ([]string, int) {
		var names []string
		var total int
		inTx(t, db, func(ctx context.Context, tx store.Tx) error {
			found, n, err := tx.SearchWords(ctx, u.ID, q, limit)
			for _, f := range found {
				names = append(names, f.Word.Surface)
			}
			total = n
			return err
		})
		return names, total
	}
	for name, c := range map[string]struct {
		q     store.WordQuery
		limit int
		want  []string
	}{
		"surface":              {store.WordQuery{Surface: "食べる"}, 8, []string{"食べる"}},
		"reading":              {store.WordQuery{Readings: []string{"たべる", "nothing"}}, 8, []string{"食べる"}},
		"meaning, exact first": {store.WordQuery{Meaning: "to eat", Readings: []string{"たべもの"}}, 8, []string{"食べ物", "食べる"}},
		"meaning case":         {store.WordQuery{Meaning: "EAT"}, 8, []string{"食べる", "食べ物"}},
		"percent literal":      {store.WordQuery{Meaning: "%"}, 8, []string{"百%"}},
		"underscore literal":   {store.WordQuery{Meaning: "e_x"}, 8, []string{"百%"}},
		"no wildcard":          {store.WordQuery{Meaning: "to_eat"}, 8, nil},
		"limit":                {store.WordQuery{Meaning: "o"}, 2, []string{"探す", "食べる"}},
		"empty":                {store.WordQuery{}, 8, nil},
	} {
		got, total := find(c.q, c.limit)
		if !slices.Equal(got, c.want) || total != 4 {
			t.Errorf("%s: %v (total %d), want %v", name, got, total, c.want)
		}
	}
}

// A session counts with 3 reviews or 1 new word, even if it was short.
func practiceByWork(t *testing.T, db store.DB) {
	u := withUser(t, db)
	reviews, word, neither := NewSession(u.ID, at, day.AddDays(-2)), NewSession(u.ID, at, day.AddDays(-1)), NewSession(u.ID, at, day)
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		for _, s := range []store.Session{reviews, word, neither} {
			if err := tx.CreateSession(ctx, s); err != nil {
				return err
			}
			if err := tx.EndSession(ctx, s.ID, store.SessionClosed, at.Add(time.Minute), 1); err != nil {
				return err
			}
		}
		return nil
	})
	for i, key := range []string{"一", "二", "三", "四"} {
		session := neither.ID // the reviews session must count by its reviews alone
		if i == 3 {
			session = word.ID
		}
		w, _ := upsert(t, db, NewWord(u.ID, key, key, session), at)
		inTx(t, db, func(ctx context.Context, tx store.Tx) error {
			c := store.Card{ID: uuid.New(), UserID: u.ID, WordID: w.ID, Due: at}
			if err := tx.CreateCard(ctx, c); err != nil {
				return err
			}
			if i == 3 {
				return nil
			}
			return tx.CreateReviewLog(ctx, store.ReviewLog{ID: uuid.New(), UserID: u.ID, CardID: c.ID, SessionID: reviews.ID,
				Result: "recalled", Mode: "production", Rating: 3, ReviewedAt: at, Due: at})
		})
	}
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, err := tx.PracticeDays(ctx, u.ID)
		if want := []domain.Date{day.AddDays(-2), day.AddDays(-1), day}; !slices.Equal(got, want) {
			t.Errorf("got %v, want %v", got, want)
		}
		return err
	})
}

func profileDefaults(t *testing.T, db store.DB) {
	u := withUser(t, db)
	inTx(t, db, func(ctx context.Context, tx store.Tx) error { return tx.CreateProfile(ctx, u.ID) })
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		p, err := tx.Profile(ctx, u.ID)
		want := store.Profile{UserID: u.ID, NativeLanguage: "English", Romaji: true, Interests: []string{}, Quirks: []string{},
			ReviewCapText: 15, ReviewCapVoice: 10}
		if err != nil || !reflect.DeepEqual(p, want) {
			t.Errorf("got %+v %v, want %+v", p, err, want)
		}
		if _, err := tx.Profile(ctx, uuid.New()); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("missing profile: %v", err)
		}
		return nil
	})
}

func sessionNotes(t *testing.T, db store.DB) {
	u := withUser(t, db)
	old, last, current := NewSession(u.ID, at, day), NewSession(u.ID, at.Add(time.Hour), day), NewSession(u.ID, at.Add(3*time.Hour), day)
	notes := store.SessionNotes{Summary: "話した", NextPlan: "好き/嫌い", GoodSentences: []string{"ナルトが好きです。", `"q"`},
		LongestJPStretchMin: 4.5, EnglishSwitches: 0}
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if _, _, err := tx.LastFinishedSession(ctx, u.ID, uuid.Nil); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("no finished session yet: %v", err)
		}
		for _, s := range []store.Session{old, last, current} {
			if err := tx.CreateSession(ctx, s); err != nil {
				return err
			}
		}
		if err := tx.EndSession(ctx, old.ID, store.SessionAutoClosed, at.Add(30*time.Minute), 30); err != nil {
			return err
		}
		if err := tx.EndSession(ctx, last.ID, store.SessionClosed, at.Add(2*time.Hour), 60); err != nil {
			return err
		}
		if err := tx.EndSession(ctx, current.ID, store.SessionClosed, at.Add(4*time.Hour), 60); err != nil {
			return err
		}
		return tx.SetSessionNotes(ctx, last.ID, notes)
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		s, n, err := tx.LastFinishedSession(ctx, u.ID, current.ID)
		if err != nil || s.ID != last.ID || !reflect.DeepEqual(n, notes) {
			t.Errorf("got %+v %+v %v", s, n, err)
		}
		s, n, err = tx.LastFinishedSession(ctx, u.ID, uuid.Nil)
		if err != nil || s.ID != current.ID || n.Summary != "" || n.EnglishSwitches != -1 || n.GoodSentences == nil {
			t.Errorf("without notes: %+v %+v %v", s, n, err)
		}
		// A later call with only a new summary keeps everything else.
		return tx.SetSessionNotes(ctx, last.ID, store.SessionNotes{Summary: "新しい", EnglishSwitches: -1})
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		_, n, err := tx.LastFinishedSession(ctx, u.ID, current.ID)
		want := notes
		want.Summary = "新しい"
		if err != nil || !reflect.DeepEqual(n, want) {
			t.Errorf("partial update: %+v %v, want %+v", n, err, want)
		}
		return nil
	})
}

func dueCards(t *testing.T, db store.DB) {
	u, other := withUser(t, db), withUser(t, db)
	s := withSession(t, db, u, at)
	cutoff := at.Add(24 * time.Hour)
	for i, due := range []time.Duration{3 * time.Hour, time.Hour, 23 * time.Hour, 24 * time.Hour, 48 * time.Hour} {
		w, _ := upsert(t, db, NewWord(u.ID, fmt.Sprint("w", i), "m", s.ID), at)
		inTx(t, db, func(ctx context.Context, tx store.Tx) error {
			return tx.CreateCard(ctx, store.Card{ID: uuid.New(), UserID: u.ID, WordID: w.ID, Due: at.Add(due)})
		})
	}
	ow, _ := upsert(t, db, NewWord(other.ID, "x", "m", uuid.Nil), at)
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		return tx.CreateCard(ctx, store.Card{ID: uuid.New(), UserID: other.ID, WordID: ow.ID, Due: at})
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, total, err := tx.DueCards(ctx, u.ID, cutoff, 2)
		var names []string
		for _, g := range got {
			names = append(names, g.Word.Surface)
		}
		if err != nil || total != 3 || !slices.Equal(names, []string{"w1", "w0"}) {
			t.Errorf("%v (total %d) %v", names, total, err)
		}
		return nil
	})
}

func stats(t *testing.T, db store.DB) {
	u := withUser(t, db)
	s := withSession(t, db, u, at)
	for i, st := range []struct {
		state     int8
		stability float64
	}{{2, 30}, {2, 21}, {2, 20.9}, {3, 40}, {0, 0}} {
		w, _ := upsert(t, db, NewWord(u.ID, fmt.Sprint("w", i), "m", s.ID), at)
		inTx(t, db, func(ctx context.Context, tx store.Tx) error {
			return tx.CreateCard(ctx, store.Card{ID: uuid.New(), UserID: u.ID, WordID: w.ID, Due: at, State: st.state, Stability: st.stability})
		})
	}
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		recent, old := NewSession(u.ID, at.Add(time.Hour), day), NewSession(u.ID, at.Add(-8*24*time.Hour), day.AddDays(-8))
		for _, x := range []store.Session{recent, old} {
			if err := tx.CreateSession(ctx, x); err != nil {
				return err
			}
		}
		if err := tx.EndSession(ctx, recent.ID, store.SessionClosed, at.Add(2*time.Hour), 25); err != nil {
			return err
		}
		if err := tx.EndSession(ctx, old.ID, store.SessionAutoClosed, at, 40); err != nil {
			return err
		}
		short := NewSession(u.ID, at.Add(3*time.Hour), day) // abandoned: not a lesson, but its minutes count
		if err := tx.CreateSession(ctx, short); err != nil {
			return err
		}
		return tx.EndSession(ctx, short.ID, store.SessionAutoClosed, at.Add(3*time.Hour), 3)
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, err := tx.Stats(ctx, u.ID, 21, at.Add(-7*24*time.Hour))
		if want := (store.Stats{Words: 5, MatureWords: 2, Sessions: 2, MinutesSince: 28}); err != nil || got != want {
			t.Errorf("got %+v %v, want %+v", got, err, want)
		}
		return nil
	})
}

// The lesson that ended last, not the one active last, is the one a retry reaches.
func latestClosed(t *testing.T, db store.DB) {
	u := withUser(t, db)
	early, late := NewSession(u.ID, at, day), NewSession(u.ID, at, day)
	early.LastActivityAt, late.LastActivityAt = at.Add(2*time.Hour), at.Add(time.Hour)
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.LatestClosedSession(ctx, u.ID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("none yet: %v", err)
		}
		for _, x := range []store.Session{early, late} {
			if err := tx.CreateSession(ctx, x); err != nil {
				return err
			}
		}
		if err := tx.EndSession(ctx, early.ID, store.SessionClosed, at.Add(2*time.Hour), 5); err != nil {
			return err
		}
		return tx.EndSession(ctx, late.ID, store.SessionClosed, at.Add(3*time.Hour), 5)
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, err := tx.LatestClosedSession(ctx, u.ID)
		if err != nil || got.ID != late.ID {
			t.Errorf("got %v %v, want the one that ended last", got.ID, err)
		}
		return nil
	})
}

func mistakes(t *testing.T, db store.DB) {
	u, other := withUser(t, db), withUser(t, db)
	ses := withSession(t, db, u, at)
	mk := func(key, status string, errors int, seen time.Duration) store.MistakePattern {
		return store.MistakePattern{ID: uuid.New(), UserID: u.ID, Key: key, Category: "particle", Description: "d",
			Errors: errors, Status: status, FirstSeenAt: at, LastSeenAt: at.Add(seen)}
	}
	pats := []store.MistakePattern{
		mk("improving-recent", "improving", 1, 5*time.Hour), mk("active-old", "active", 9, time.Hour),
		mk("active-new", "active", 1, 4*time.Hour), mk("fixed", "fixed", 5, 6*time.Hour), mk("active-mid", "active", 2, 2*time.Hour),
	}
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		for _, p := range pats {
			if err := tx.SaveMistakePattern(ctx, p); err != nil {
				return err
			}
		}
		foreign := mk("active-new", "active", 50, 9*time.Hour)
		foreign.UserID = other.ID
		return tx.SaveMistakePattern(ctx, foreign)
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, err := tx.MistakePattern(ctx, u.ID, "active-new")
		if err != nil || got.ID != pats[2].ID || got.Errors != 1 {
			t.Errorf("%+v %v", got, err)
		}
		got.Errors, got.ExampleWrong, got.LastSeenAt = 7, "私は学校に勉強します", at.Add(7*time.Hour)
		got.LastCorrectAt, got.LastCorrectSessionID = at.Add(8*time.Hour), ses.ID
		if err := tx.SaveMistakePattern(ctx, got); err != nil {
			return err
		}
		if _, err := tx.MistakePattern(ctx, u.ID, "nope"); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("unknown key: %v", err)
		}
		if err := tx.CreateMistakeEvent(ctx, store.MistakeEvent{ID: uuid.New(), PatternID: got.ID, SessionID: ses.ID,
			Kind: "error", Wrong: "学校に勉強", Right: "学校で勉強", CreatedAt: at}); err != nil {
			return err
		}
		// A correct use and an error without a sentence are not listed.
		for _, e := range []store.MistakeEvent{{Kind: "correct_use", Wrong: "x"}, {Kind: "error"}} {
			e.ID, e.PatternID, e.SessionID, e.CreatedAt = uuid.New(), got.ID, ses.ID, at
			if err := tx.CreateMistakeEvent(ctx, e); err != nil {
				return err
			}
		}
		return nil
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, err := tx.MistakePattern(ctx, u.ID, "active-new")
		if err != nil {
			return err
		}
		if w, err := tx.SessionErrorWrongs(ctx, ses.ID, got.ID); err != nil || !slices.Equal(w, []string{"学校に勉強"}) {
			t.Errorf("session error wrongs %v %v", w, err)
		}
		if w, err := tx.SessionErrorWrongs(ctx, uuid.New(), got.ID); err != nil || len(w) != 0 {
			t.Errorf("another session: %v %v", w, err)
		}
		if w, err := tx.SessionErrorWrongs(ctx, ses.ID, pats[0].ID); err != nil || len(w) != 0 {
			t.Errorf("another pattern: %v %v", w, err)
		}
		return nil
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		focus, err := tx.FocusMistakes(ctx, u.ID, 3)
		var keys []string
		for _, f := range focus {
			keys = append(keys, f.Key)
		}
		if want := []string{"active-new", "active-mid", "active-old"}; err != nil || !slices.Equal(keys, want) {
			t.Errorf("focus %v %v, want %v", keys, err, want)
		}
		if focus[0].Errors != 7 || focus[0].ExampleWrong != "私は学校に勉強します" {
			t.Errorf("update lost: %+v", focus[0])
		}
		if !focus[0].LastCorrectAt.Equal(at.Add(8*time.Hour)) || focus[0].LastCorrectSessionID != ses.ID {
			t.Errorf("last counted correct use lost: %+v", focus[0])
		}
		if !focus[1].LastCorrectAt.IsZero() || focus[1].LastCorrectSessionID != uuid.Nil {
			t.Errorf("a pattern with no counted use: %+v", focus[1])
		}
		all, err := tx.PatternKeys(ctx, u.ID, 20)
		if want := []string{"active-new", "improving-recent", "active-mid", "active-old", "fixed"}; err != nil || !slices.Equal(all, want) {
			t.Errorf("keys %v %v, want %v", all, err, want)
		}
		if two, _ := tx.PatternKeys(ctx, u.ID, 2); len(two) != 2 {
			t.Errorf("limit: %v", two)
		}
		return nil
	})
	err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		dup := mk("active-new", "active", 1, 0)
		return tx.SaveMistakePattern(ctx, dup)
	})
	if !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("a second pattern with the same key: %v", err)
	}
}

func profileUpdates(t *testing.T, db store.DB) {
	u, other := withUser(t, db), withUser(t, db)
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateProfile(ctx, u.ID); err != nil {
			return err
		}
		return tx.CreateProfile(ctx, other.ID)
	})
	want := store.Profile{UserID: u.ID, NativeLanguage: "English", Level: "upper_beginner", Goal: "basic conversation",
		GoalDeadline: domain.Date{Year: 2027, Month: time.March, Day: 1}, Romaji: false, TeachingNotes: "- 2026-12-09: short questions",
		Interests: []string{"Naruto", `"quotes"`}, Quirks: []string{"Asta as ashita"}, ReviewCapText: 20, ReviewCapVoice: 8,
		OnboardedAt: at}
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if err := tx.SaveProfile(ctx, want, at); err != nil {
			return err
		}
		u.DisplayName, u.Timezone = "新しい名前", "Europe/Berlin"
		return tx.UpdateUser(ctx, u)
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, err := tx.Profile(ctx, u.ID)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("got %+v %v, want %+v", got, err, want)
		}
		gotU, err := tx.LockUser(ctx, u.ID)
		if err != nil || gotU.DisplayName != "新しい名前" || gotU.Timezone != "Europe/Berlin" {
			t.Errorf("user %+v %v", gotU, err)
		}
		if p, _ := tx.Profile(ctx, other.ID); p.Goal != "" {
			t.Errorf("another learner's profile changed: %+v", p)
		}
		return nil
	})
	cleared := want
	cleared.GoalDeadline, cleared.OnboardedAt, cleared.Interests = domain.Date{}, time.Time{}, []string{}
	inTx(t, db, func(ctx context.Context, tx store.Tx) error { return tx.SaveProfile(ctx, cleared, at) })
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if got, err := tx.Profile(ctx, u.ID); err != nil || !reflect.DeepEqual(got, cleared) {
			t.Errorf("clearing: %+v %v", got, err)
		}
		return nil
	})
}

func newPlan(u uuid.UUID, weeks int) (store.Plan, []store.Unit) {
	p := store.Plan{ID: uuid.New(), UserID: u, Title: "3 months", Goal: "basic conversation", StartDate: day, Status: "active", CreatedAt: at}
	var units []store.Unit
	for w := 1; w <= weeks; w++ {
		status := "upcoming"
		if w == 1 {
			status = "current"
		}
		units = append(units, store.Unit{ID: uuid.New(), PlanID: p.ID, Week: w, Situation: fmt.Sprint("week ", w),
			GrammarPoints: []string{"は", "です"}, TargetWords: 20, CanDo: "I can", Checkpoint: "chat", Status: status})
	}
	return p, units
}

func plans(t *testing.T, db store.DB) {
	u := withUser(t, db)
	p, units := newPlan(u.ID, 3)
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if _, _, err := tx.ActivePlan(ctx, u.ID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("no plan yet: %v", err)
		}
		return tx.CreatePlan(ctx, p, units)
	})
	p2, units2 := newPlan(u.ID, 2)
	if err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error { return tx.CreatePlan(ctx, p2, units2) }); !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("a second active plan: %v", err)
	}
	ses := NewSession(u.ID, at, day)
	ses.PlanUnitID = units[0].ID
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateSession(ctx, ses); err != nil {
			return err
		}
		w := NewWord(u.ID, "一", "one", ses.ID)
		w.PlanUnitID = units[0].ID
		if _, _, err := tx.UpsertWord(ctx, w, at); err != nil {
			return err
		}
		if err := tx.SetUnitStatus(ctx, units[0].ID, "done", at); err != nil {
			return err
		}
		return tx.SetUnitStatus(ctx, units[1].ID, "current", time.Time{})
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		gotP, gotU, err := tx.ActivePlan(ctx, u.ID)
		if err != nil || gotP.ID != p.ID || gotP.StartDate != day || len(gotU) != 3 || gotU[0].Status != "done" ||
			!gotU[0].CompletedAt.Equal(at) || gotU[1].Status != "current" || !slices.Equal(gotU[2].GrammarPoints, []string{"は", "です"}) {
			t.Errorf("%+v %+v %v", gotP, gotU, err)
		}
		if n, err := tx.UnitWords(ctx, units[0].ID); err != nil || n != 1 {
			t.Errorf("unit words %d %v", n, err)
		}
		return tx.ArchivePlan(ctx, u.ID, p.ID)
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if _, _, err := tx.ActivePlan(ctx, u.ID); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("archived plan is still active: %v", err)
		}
		return tx.CreatePlan(ctx, p2, units2)
	})
}

func tallies(t *testing.T, db store.DB) {
	u := withUser(t, db)
	s1, s2 := NewSession(u.ID, at, day.AddDays(-3)), NewSession(u.ID, at.Add(time.Hour), day)
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		for _, x := range []store.Session{s1, s2} {
			if err := tx.CreateSession(ctx, x); err != nil {
				return err
			}
			if err := tx.EndSession(ctx, x.ID, store.SessionClosed, at.Add(2*time.Hour), 20); err != nil {
				return err
			}
		}
		return tx.SetSessionNotes(ctx, s2.ID, store.SessionNotes{Summary: "s", LongestJPStretchMin: 3.5, EnglishSwitches: 2})
	})
	results := []string{"recalled", "recalled_with_hint", "failed"}
	for i, key := range []string{"一", "二", "三"} {
		nw := NewWord(u.ID, key, key, s2.ID)
		nw.CreatedAt = at.Add(time.Duration(i) * time.Hour)
		w, _ := upsert(t, db, nw, at)
		inTx(t, db, func(ctx context.Context, tx store.Tx) error {
			c := store.Card{ID: uuid.New(), UserID: u.ID, WordID: w.ID, Due: at, State: []int8{2, 1, 3}[i], Stability: 30}
			if err := tx.CreateCard(ctx, c); err != nil {
				return err
			}
			return tx.CreateReviewLog(ctx, store.ReviewLog{ID: uuid.New(), UserID: u.ID, CardID: c.ID, SessionID: s2.ID,
				Result: results[i], Mode: "production", Rating: 3, ReviewedAt: at.Add(time.Duration(i) * time.Hour), Due: at,
				Answer: []string{"", "答え二", "答え三"}[i]})
		})
	}
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		for _, m := range []store.MistakePattern{
			{ID: uuid.New(), UserID: u.ID, Key: "a", Category: "other", Description: "d", Status: "active", FirstSeenAt: at, LastSeenAt: at},
			{ID: uuid.New(), UserID: u.ID, Key: "b", Category: "other", Description: "d", Status: "fixed", FirstSeenAt: at, LastSeenAt: at.Add(time.Hour)},
			{ID: uuid.New(), UserID: u.ID, Key: "c", Category: "other", Description: "d", Status: "fixed", FirstSeenAt: at, LastSeenAt: at.Add(-time.Hour)},
		} {
			if err := tx.SaveMistakePattern(ctx, m); err != nil {
				return err
			}
		}
		return nil
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		rows, err := tx.SessionRows(ctx, u.ID, day.AddDays(-1), day)
		if err != nil || len(rows) != 1 || rows[0].Session.ID != s2.ID || rows[0].Notes.EnglishSwitches != 2 {
			t.Errorf("rows %+v %v", rows, err)
		}
		if all, _ := tx.SessionRows(ctx, u.ID, day.AddDays(-7), day); len(all) != 2 || all[0].Session.ID != s1.ID {
			t.Errorf("order %+v", all)
		}
		r, err := tx.ReviewTally(ctx, u.ID, at.Add(time.Hour))
		if err != nil || r != (store.ReviewTally{Count: 2, Recalled: 0, Hinted: 1, Answered: 2}) {
			t.Errorf("reviews %+v %v", r, err)
		}
		// Only reviews with an answer, newest first, from since on, at most limit.
		ans, err := tx.AnsweredReviews(ctx, u.ID, at, 5)
		if err != nil || len(ans) != 2 || ans[0].Word != "三" || ans[0].Answer != "答え三" || ans[0].Result != "failed" ||
			ans[1].Word != "二" || ans[1].Answer != "答え二" || ans[1].Result != "recalled_with_hint" {
			t.Errorf("answered reviews %+v %v", ans, err)
		}
		if ans[0].SessionID == uuid.Nil {
			t.Errorf("answered review lacks its session: %+v", ans[0])
		}
		if one, err := tx.AnsweredReviews(ctx, u.ID, at, 1); err != nil || len(one) != 1 || one[0].Word != "三" {
			t.Errorf("answered reviews limit 1: %+v %v", one, err)
		}
		if late, err := tx.AnsweredReviews(ctx, u.ID, at.Add(2*time.Hour), 5); err != nil || len(late) != 1 || late[0].Word != "三" {
			t.Errorf("answered reviews since: %+v %v", late, err)
		}
		if other, err := tx.AnsweredReviews(ctx, uuid.New(), at, 5); err != nil || len(other) != 0 {
			t.Errorf("answered reviews of another user: %+v %v", other, err)
		}
		w, err := tx.WordTally(ctx, u.ID, at.Add(time.Hour), 21)
		if err != nil || w != (store.WordTally{Total: 3, AddedSince: 2, Mature: 1, Learning: 2}) {
			t.Errorf("words %+v %v", w, err)
		}
		open, fixed, err := tx.MistakeTally(ctx, u.ID, at)
		if err != nil || open != 1 || fixed != 1 {
			t.Errorf("mistakes %d %d %v", open, fixed, err)
		}
		pa, err := tx.MistakePattern(ctx, u.ID, "a")
		if err != nil {
			return err
		}
		for _, kind := range []string{"error", "error", "correct_use"} {
			if err := tx.CreateMistakeEvent(ctx, store.MistakeEvent{ID: uuid.New(), PatternID: pa.ID, SessionID: s2.ID, Kind: kind, CreatedAt: at}); err != nil {
				return err
			}
		}
		a2, err := tx.SessionActivity(ctx, s2.ID)
		if err != nil || a2 != (store.SessionActivity{Words: 3, Reviews: 3, Mistakes: 2}) {
			t.Errorf("activity %+v %v", a2, err)
		}
		if a1, err := tx.SessionActivity(ctx, s1.ID); err != nil || a1 != (store.SessionActivity{}) {
			t.Errorf("empty session activity %+v %v", a1, err)
		}
		return nil
	})
}

func dashboardLists(t *testing.T, db store.DB) {
	u, other := withUser(t, db), withUser(t, db)
	ses := withSession(t, db, u, at)
	// state, stability, lapses, due offset in hours, created offset in hours
	specs := []struct {
		key                   string
		state                 int8
		stability             float64
		lapses                uint64
		dueHours, createdHour int
	}{
		{"一", 2, 30, 0, 48, 0}, {"二", 1, 1, 1, -2, 1}, {"三", 3, 2, 2, -1, 2}, {"四", 2, 5, 0, 1, 3},
	}
	for _, sp := range specs {
		w := NewWord(u.ID, sp.key, sp.key, ses.ID)
		w.CreatedAt = at.Add(time.Duration(sp.createdHour) * time.Hour)
		got, _ := upsert(t, db, w, at)
		inTx(t, db, func(ctx context.Context, tx store.Tx) error {
			return tx.CreateCard(ctx, store.Card{ID: uuid.New(), UserID: u.ID, WordID: got.ID, Due: at.Add(time.Duration(sp.dueHours) * time.Hour),
				State: sp.state, Stability: sp.stability, Lapses: sp.lapses})
		})
	}
	otherSes := withSession(t, db, other, at)
	upsert(t, db, NewWord(other.ID, "五", "five", otherSes.ID), at)
	keys := func(wcs []store.WordCard) string {
		var out []string
		for _, wc := range wcs {
			out = append(out, wc.Word.SurfaceNorm)
		}
		return strings.Join(out, "")
	}
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		for _, c := range []struct {
			f     store.WordFilter
			limit int
			want  string
			n     int
		}{
			{store.WordFilter{}, 10, "四三二一", 4},
			{store.WordFilter{}, 2, "四三", 4},
			{store.WordFilter{Kind: "due", DueBefore: at}, 10, "二三", 2},
			{store.WordFilter{Kind: "learning"}, 10, "三二", 2},
			{store.WordFilter{Kind: "mature", MatureStability: 21}, 10, "一", 1},
			{store.WordFilter{Kind: "lapsed"}, 10, "三二", 2},
		} {
			got, n, err := tx.ListWords(ctx, u.ID, c.f, c.limit)
			if err != nil || keys(got) != c.want || n != c.n {
				t.Errorf("%+v: got %q %d %v, want %q %d", c.f, keys(got), n, err, c.want, c.n)
			}
		}
		return nil
	})
	mk := func(key, status string, seen int) store.MistakePattern {
		return store.MistakePattern{ID: uuid.New(), UserID: u.ID, Key: key, Category: "other", Description: "d", Status: status,
			FirstSeenAt: at, LastSeenAt: at.Add(time.Duration(seen) * time.Hour)}
	}
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		for _, m := range []store.MistakePattern{mk("fixed-new", "fixed", 9), mk("improving", "improving", 5), mk("active-old", "active", 1), mk("active-new", "active", 3)} {
			if err := tx.SaveMistakePattern(ctx, m); err != nil {
				return err
			}
		}
		om := mk("theirs", "active", 1)
		om.ID, om.UserID = uuid.New(), other.ID
		return tx.SaveMistakePattern(ctx, om)
	})
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		got, err := tx.ListMistakes(ctx, u.ID, 10)
		var ks []string
		for _, m := range got {
			ks = append(ks, m.Key)
		}
		if want := []string{"active-new", "active-old", "improving", "fixed-new"}; err != nil || !slices.Equal(ks, want) {
			t.Errorf("mistakes %v %v, want %v", ks, err, want)
		}
		if two, _ := tx.ListMistakes(ctx, u.ID, 2); len(two) != 2 {
			t.Errorf("limit %v", two)
		}
		return nil
	})
}
