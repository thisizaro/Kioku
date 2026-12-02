// Package memstore is an in-memory store for fast tests. Transactions run one at a time.
package memstore

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
)

type state struct {
	users    map[uuid.UUID]store.User
	profiles map[uuid.UUID]bool
	tokens   map[uuid.UUID]store.Token
	sessions map[uuid.UUID]store.Session
}

func (s state) clone() state {
	return state{users: maps.Clone(s.users), profiles: maps.Clone(s.profiles), tokens: maps.Clone(s.tokens), sessions: maps.Clone(s.sessions)}
}

// DB implements store.DB.
type DB struct {
	mu   sync.Mutex
	data state
}

// New returns an empty store.
func New() *DB {
	return &DB{data: state{users: map[uuid.UUID]store.User{}, profiles: map[uuid.UUID]bool{}, tokens: map[uuid.UUID]store.Token{}, sessions: map[uuid.UUID]store.Session{}}}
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
	u.CreatedAt = micro(u.CreatedAt)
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

func (t *tx) CreateProfile(ctx context.Context, userID uuid.UUID) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if _, ok := t.data.users[userID]; !ok {
		return t.fail(store.ErrNotFound)
	}
	if t.data.profiles[userID] {
		return t.fail(store.ErrDuplicate)
	}
	t.data.profiles[userID] = true
	return nil
}

func (t *tx) CreateToken(ctx context.Context, tok store.Token) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if _, ok := t.data.users[tok.UserID]; !ok {
		return t.fail(store.ErrNotFound)
	}
	for _, other := range t.data.tokens {
		if other.ID == tok.ID || other.Hash == tok.Hash {
			return t.fail(store.ErrDuplicate)
		}
	}
	tok.CreatedAt = micro(tok.CreatedAt)
	tok.LastUsedAt, tok.RevokedAt = micro(tok.LastUsedAt), micro(tok.RevokedAt)
	t.data.tokens[tok.ID] = tok
	return nil
}

func (t *tx) TokenByHash(ctx context.Context, hash string) (store.Token, error) {
	if err := t.check(ctx); err != nil {
		return store.Token{}, err
	}
	for _, tok := range t.data.tokens {
		if tok.Hash == hash {
			return tok, nil
		}
	}
	return store.Token{}, store.ErrNotFound
}

func (t *tx) TouchToken(ctx context.Context, id uuid.UUID, at time.Time, every time.Duration) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	tok, ok := t.data.tokens[id]
	if !ok {
		return nil // as in Postgres, an update that matches nothing is not an error
	}
	if tok.LastUsedAt.IsZero() || !tok.LastUsedAt.After(at.Add(-every)) {
		tok.LastUsedAt = micro(at)
		t.data.tokens[id] = tok
	}
	return nil
}

func (t *tx) RevokeTokens(ctx context.Context, userID uuid.UUID, label string, at time.Time) (int, error) {
	if err := t.check(ctx); err != nil {
		return 0, err
	}
	n := 0
	for id, tok := range t.data.tokens {
		if tok.UserID == userID && tok.Label == label && tok.RevokedAt.IsZero() {
			tok.RevokedAt = micro(at)
			t.data.tokens[id] = tok
			n++
		}
	}
	return n, nil
}

// micro stores times as Postgres does: UTC, microseconds. The zero time stays zero.
func micro(t time.Time) time.Time {
	if t.IsZero() {
		return t
	}
	return t.UTC().Truncate(time.Microsecond)
}

func (t *tx) CreateSession(ctx context.Context, s store.Session) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if _, ok := t.data.users[s.UserID]; !ok {
		return t.fail(store.ErrNotFound)
	}
	if _, taken := t.data.sessions[s.ID]; taken {
		return t.fail(store.ErrDuplicate)
	}
	s.StartedAt, s.LastActivityAt, s.EndedAt = micro(s.StartedAt), micro(s.LastActivityAt), micro(s.EndedAt)
	t.data.sessions[s.ID] = s
	return nil
}

func (t *tx) Session(ctx context.Context, userID, id uuid.UUID) (store.Session, error) {
	if err := t.check(ctx); err != nil {
		return store.Session{}, err
	}
	s, ok := t.data.sessions[id]
	if !ok || s.UserID != userID {
		return store.Session{}, store.ErrNotFound
	}
	return s, nil
}

func (t *tx) LatestSession(ctx context.Context, userID uuid.UUID, status string) (store.Session, error) {
	if err := t.check(ctx); err != nil {
		return store.Session{}, err
	}
	var best store.Session
	for _, s := range t.data.sessions {
		if s.UserID == userID && s.Status == status && (best.ID == uuid.Nil || s.LastActivityAt.After(best.LastActivityAt)) {
			best = s
		}
	}
	if best.ID == uuid.Nil {
		return store.Session{}, store.ErrNotFound
	}
	return best, nil
}

func (t *tx) update(ctx context.Context, id uuid.UUID, f func(*store.Session)) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	s, ok := t.data.sessions[id]
	if !ok {
		return nil // as in Postgres, an update that matches nothing is not an error
	}
	f(&s)
	t.data.sessions[id] = s
	return nil
}

func (t *tx) TouchSession(ctx context.Context, id uuid.UUID, at time.Time) error {
	return t.update(ctx, id, func(s *store.Session) { s.LastActivityAt = micro(at) })
}

func (t *tx) SetSessionMode(ctx context.Context, id uuid.UUID, mode string) error {
	return t.update(ctx, id, func(s *store.Session) { s.Mode = mode })
}

func (t *tx) EndSession(ctx context.Context, id uuid.UUID, status string, endedAt time.Time, minutes int) error {
	return t.update(ctx, id, func(s *store.Session) {
		s.Status, s.EndedAt, s.Minutes = status, micro(endedAt), minutes
	})
}

func (t *tx) OpenSessionsIdleSince(ctx context.Context, userID uuid.UUID, before time.Time) ([]store.Session, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	var out []store.Session
	for _, s := range t.data.sessions {
		if s.UserID == userID && s.Status == store.SessionOpen && s.LastActivityAt.Before(before) {
			out = append(out, s)
		}
	}
	return out, nil
}

// PracticeDays counts minutes only; reviews and new words join in T1.7, with their tables.
func (t *tx) PracticeDays(ctx context.Context, userID uuid.UUID) ([]domain.Date, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	var out []domain.Date
	for _, s := range t.data.sessions {
		minutes := s.Minutes
		if s.Status == store.SessionOpen {
			minutes = int(s.LastActivityAt.Sub(s.StartedAt).Minutes())
		}
		if s.UserID == userID && minutes >= store.PracticeMinutes && !slices.Contains(out, s.LocalDate) {
			out = append(out, s.LocalDate)
		}
	}
	slices.SortFunc(out, func(a, b domain.Date) int { return a.Sub(b) })
	return out, nil
}
