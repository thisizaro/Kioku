// Package postgres implements the store on PostgreSQL. It is the only package that imports pgx.
package postgres

import (
	"context"
	"errors"
	"fmt"
	"net"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/thisizaro/kioku/internal/store"
)

const (
	maxConns        = 5 // Neon's free plan and Cloud Run concurrency both favour a small pool
	uniqueViolation = "23505"
	txFailed        = 'E' // transaction status sent by the server after a failed statement
)

var errAborted = errors.New("a statement failed inside the savepoint")

// errBadURL replaces pgx's parse error, which can quote parts of the URL.
var errBadURL = errors.New("the database URL is not valid")

// Option adjusts a connection.
type Option func(*pgx.ConnConfig)

// WithSchema makes every connection use one schema. Tests use it to stay apart.
func WithSchema(name string) Option {
	return func(c *pgx.ConnConfig) { c.RuntimeParams["search_path"] = name }
}

// DB implements store.DB.
type DB struct{ pool *pgxpool.Pool }

// Open prepares a connection pool. It does not connect yet.
func Open(ctx context.Context, url string, opts ...Option) (*DB, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, errBadURL
	}
	cfg.MaxConns = maxConns
	cfg.MinConns = 0 // an idle instance must let Neon sleep
	cfg.MaxConnIdleTime = 2 * time.Minute
	cfg.PingTimeout = 2 * time.Second // a dead idle connection is dropped instead of blocking a request
	bound(cfg.ConnConfig, opts)
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, fmt.Errorf("open pool: %w", err)
	}
	return &DB{pool}, nil
}

// bound sets what the URL must not change.
func bound(c *pgx.ConnConfig, opts []Option) {
	// Neon's pooled endpoint is PgBouncer in transaction mode: no statement may outlive one.
	c.DefaultQueryExecMode = pgx.QueryExecModeExec
	c.ConnectTimeout = 5 * time.Second
	for _, o := range opts {
		o(c)
	}
}

// hideConnect replaces connection errors, whose text names the host, user and database and,
// for a badly escaped URL, parts of the password. It keeps the SQLSTATE and the context error.
func hideConnect(err error) error {
	var ce *pgconn.ConnectError
	if !errors.As(err, &ce) {
		return err
	}
	reason := "unreachable"
	var pg *pgconn.PgError
	var dns *net.DNSError
	switch {
	case errors.As(err, &pg):
		reason = "SQLSTATE " + pg.Code
	case errors.Is(err, context.Canceled):
		return fmt.Errorf("cannot connect to the database: %w", context.Canceled)
	case errors.Is(err, context.DeadlineExceeded):
		return fmt.Errorf("cannot connect to the database: %w", context.DeadlineExceeded)
	case errors.As(err, &dns):
		reason = "host name not found"
	}
	return fmt.Errorf("cannot connect to the database (%s)", reason)
}

// Close waits for connections to be returned and closes them.
func (d *DB) Close() { d.pool.Close() }

// Ping implements store.DB.
func (d *DB) Ping(ctx context.Context) error {
	if err := d.pool.Ping(ctx); err != nil {
		return fmt.Errorf("ping: %w", hideConnect(err))
	}
	return nil
}

// InTx implements store.DB.
func (d *DB) InTx(ctx context.Context, f func(context.Context, store.Tx) error) error {
	return hideConnect(pgx.BeginFunc(ctx, d.pool, func(t pgx.Tx) error { return f(ctx, tx{t}) }))
}

type tx struct{ pgx.Tx }

func (t tx) Savepoint(ctx context.Context, f func(store.Tx) error) error {
	inner, err := t.Begin(ctx)
	if err != nil {
		return fmt.Errorf("savepoint: %w", err)
	}
	released := false
	defer func() {
		if !released { // an error or a panic
			_ = inner.Rollback(ctx) // if this fails too, the outer transaction cannot commit
		}
	}()
	if err := f(tx{inner}); err != nil {
		return err
	}
	// f may have ignored a failed statement. RELEASE would then fail and leave the outer
	// transaction unusable, while rolling back keeps the failure inside.
	if t.Conn().PgConn().TxStatus() == txFailed {
		return errAborted
	}
	if err := inner.Commit(ctx); err != nil {
		return fmt.Errorf("release savepoint: %w", err)
	}
	released = true
	return nil
}

func (t tx) CreateUser(ctx context.Context, u store.User) error {
	_, err := t.Exec(ctx, `INSERT INTO users (id, display_name, timezone, created_at) VALUES ($1, $2, $3, $4)`,
		u.ID, u.DisplayName, u.Timezone, u.CreatedAt)
	return wrap("create user", err)
}

func (t tx) LockUser(ctx context.Context, id uuid.UUID) (store.User, error) {
	u := store.User{ID: id}
	err := t.QueryRow(ctx, `SELECT display_name, timezone, created_at FROM users WHERE id = $1 FOR UPDATE`, id).
		Scan(&u.DisplayName, &u.Timezone, &u.CreatedAt)
	if err != nil {
		return store.User{}, wrap("lock user", err)
	}
	u.CreatedAt = u.CreatedAt.UTC()
	return u, nil
}

// wrap adds context and translates the errors that callers handle.
func wrap(op string, err error) error {
	var pg *pgconn.PgError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pgx.ErrNoRows):
		return fmt.Errorf("%s: %w", op, store.ErrNotFound)
	case errors.As(err, &pg) && pg.Code == uniqueViolation:
		return fmt.Errorf("%s: %w", op, store.ErrDuplicate)
	}
	return fmt.Errorf("%s: %w", op, err)
}
