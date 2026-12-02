// Package memstore is an in-memory store for fast tests. Transactions run one at a time.
package memstore

import (
	"context"
	"errors"
	"maps"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/store"
)

type state struct {
	users map[uuid.UUID]store.User
}

func (s state) clone() state {
	return state{users: maps.Clone(s.users)}
}

// DB implements store.DB.
type DB struct {
	mu   sync.Mutex
	data state
}

// New returns an empty store.
func New() *DB {
	return &DB{data: state{users: map[uuid.UUID]store.User{}}}
}

// InTx implements store.DB.
func (d *DB) InTx(ctx context.Context, f func(context.Context, store.Tx) error) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return err
	}
	t := &tx{data: d.data.clone()}
	defer func() { t.done = true }()
	if err := f(ctx, t); err != nil {
		return err
	}
	if err := t.check(ctx); err != nil {
		return err
	}
	d.data = t.data
	return nil
}

// Ping implements store.DB.
func (d *DB) Ping(ctx context.Context) error { return ctx.Err() }

var (
	// errAborted mirrors Postgres, where a failed statement ends its transaction.
	errAborted = errors.New("the transaction has failed and cannot continue")
	errDone    = errors.New("the transaction has ended")
)

type tx struct {
	data    state
	aborted bool
	done    bool
}

// check runs before every statement.
func (t *tx) check(ctx context.Context) error {
	if t.done {
		return errDone
	}
	if t.aborted {
		return errAborted
	}
	if err := ctx.Err(); err != nil {
		return t.fail(err)
	}
	return nil
}

// fail marks the transaction as failed, as a constraint violation does in Postgres.
func (t *tx) fail(err error) error {
	t.aborted = true
	return err
}

func (t *tx) Savepoint(ctx context.Context, f func(store.Tx) error) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	inner := &tx{data: t.data.clone()}
	defer func() { inner.done = true }()
	if err := f(inner); err != nil {
		return err
	}
	if err := inner.check(ctx); err != nil {
		return err
	}
	t.data = inner.data
	return nil
}

func (t *tx) CreateUser(ctx context.Context, u store.User) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if _, taken := t.data.users[u.ID]; taken {
		return t.fail(store.ErrDuplicate)
	}
	u.CreatedAt = u.CreatedAt.UTC().Truncate(time.Microsecond)
	t.data.users[u.ID] = u
	return nil
}

func (t *tx) LockUser(ctx context.Context, id uuid.UUID) (store.User, error) {
	if err := t.check(ctx); err != nil {
		return store.User{}, err
	}
	u, ok := t.data.users[id]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return u, nil
}
