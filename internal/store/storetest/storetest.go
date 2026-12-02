// Package storetest is the contract every store implementation must meet. The in-memory fake
// and Postgres run the same tests, so the fake cannot drift from the real behaviour.
package storetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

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
		"round trip":                       roundTrip,
		"unknown user":                     unknownUser,
		"duplicate user":                   duplicateUser,
		"rollback":                         rollback,
		"rollback on panic":                rollbackOnPanic,
		"savepoint rollback":               savepointRollback,
		"savepoint keeps":                  savepointKeeps,
		"constraint in savepoint":          constraintInSavepoint,
		"writes serialise":                 writesSerialise,
		"swallowed duplicate":              swallowedDuplicate,
		"cancelled inside":                 cancelledInside,
		"swallowed duplicate in savepoint": swallowedInSavepoint,
		"panic in savepoint":               panicInSavepoint,
		"cancelled statement":              cancelledStatement,
		"tx used after its end":            usedAfterEnd,
		"microseconds":                     microseconds,
		"cancelled context":                cancelledContext,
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
