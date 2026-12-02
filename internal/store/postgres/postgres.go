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

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
)

const (
	maxConns            = 5 // Neon's free plan and Cloud Run concurrency both favour a small pool
	uniqueViolation     = "23505"
	foreignKeyViolation = "23503"
	txFailed            = 'E' // transaction status sent by the server after a failed statement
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
	case errors.As(err, &pg) && pg.Code == foreignKeyViolation:
		return fmt.Errorf("%s: %w", op, store.ErrNotFound)
	}
	return fmt.Errorf("%s: %w", op, err)
}

func (t tx) CreateProfile(ctx context.Context, userID uuid.UUID) error {
	_, err := t.Exec(ctx, `INSERT INTO learner_profiles (user_id) VALUES ($1)`, userID)
	return wrap("create profile", err)
}

func (t tx) CreateToken(ctx context.Context, tok store.Token) error {
	_, err := t.Exec(ctx, `INSERT INTO api_tokens (id, user_id, label, token_hash, created_at, last_used_at, revoked_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		tok.ID, tok.UserID, tok.Label, tok.Hash, tok.CreatedAt, nullTime(tok.LastUsedAt), nullTime(tok.RevokedAt))
	return wrap("create token", err)
}

func (t tx) TokenByHash(ctx context.Context, hash string) (store.Token, error) {
	tok := store.Token{Hash: hash}
	var used, revoked *time.Time
	err := t.QueryRow(ctx, `SELECT id, user_id, label, created_at, last_used_at, revoked_at
		FROM api_tokens WHERE token_hash = $1`, hash).
		Scan(&tok.ID, &tok.UserID, &tok.Label, &tok.CreatedAt, &used, &revoked)
	if err != nil {
		return store.Token{}, wrap("find token", err)
	}
	tok.CreatedAt, tok.LastUsedAt, tok.RevokedAt = tok.CreatedAt.UTC(), fromNull(used), fromNull(revoked)
	return tok, nil
}

func (t tx) TouchToken(ctx context.Context, id uuid.UUID, at time.Time, every time.Duration) error {
	_, err := t.Exec(ctx, `UPDATE api_tokens SET last_used_at = $2
		WHERE id = $1 AND (last_used_at IS NULL OR last_used_at <= $3)`, id, at, at.Add(-every))
	return wrap("touch token", err)
}

func (t tx) RevokeTokens(ctx context.Context, userID uuid.UUID, label string, at time.Time) (int, error) {
	tag, err := t.Exec(ctx, `UPDATE api_tokens SET revoked_at = $3
		WHERE user_id = $1 AND label = $2 AND revoked_at IS NULL`, userID, label, at)
	if err != nil {
		return 0, wrap("revoke tokens", err)
	}
	return int(tag.RowsAffected()), nil
}

func nullTime(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func fromNull(t *time.Time) time.Time {
	if t == nil {
		return time.Time{}
	}
	return t.UTC()
}

const sessionColumns = `id, user_id, status, mode, started_at, last_activity_at, ended_at, local_date::text, coalesce(minutes, 0)`

func scanSession(row pgx.Row) (store.Session, error) {
	var s store.Session
	var ended *time.Time
	var day string
	if err := row.Scan(&s.ID, &s.UserID, &s.Status, &s.Mode, &s.StartedAt, &s.LastActivityAt, &ended, &day, &s.Minutes); err != nil {
		return store.Session{}, err
	}
	d, err := domain.ParseDate(day)
	if err != nil {
		return store.Session{}, fmt.Errorf("session date: %w", err)
	}
	s.LocalDate = d
	s.StartedAt, s.LastActivityAt, s.EndedAt = s.StartedAt.UTC(), s.LastActivityAt.UTC(), fromNull(ended)
	return s, nil
}

func (t tx) CreateSession(ctx context.Context, s store.Session) error {
	// Dates go in as text: in exec mode a time.Time sent to a date column can shift by a day.
	_, err := t.Exec(ctx, `INSERT INTO sessions (id, user_id, status, mode, started_at, last_activity_at, ended_at, local_date, minutes)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::date, $9)`,
		s.ID, s.UserID, s.Status, s.Mode, s.StartedAt, s.LastActivityAt, nullTime(s.EndedAt), s.LocalDate.String(), nullInt(s.Minutes))
	return wrap("create session", err)
}

func (t tx) Session(ctx context.Context, userID, id uuid.UUID) (store.Session, error) {
	s, err := scanSession(t.QueryRow(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id = $1 AND user_id = $2`, id, userID))
	return s, wrap("find session", err)
}

func (t tx) LatestSession(ctx context.Context, userID uuid.UUID, status string) (store.Session, error) {
	s, err := scanSession(t.QueryRow(ctx, `SELECT `+sessionColumns+` FROM sessions
		WHERE user_id = $1 AND status = $2 ORDER BY last_activity_at DESC LIMIT 1`, userID, status))
	return s, wrap("latest session", err)
}

func (t tx) TouchSession(ctx context.Context, id uuid.UUID, at time.Time) error {
	_, err := t.Exec(ctx, `UPDATE sessions SET last_activity_at = $2 WHERE id = $1`, id, at)
	return wrap("touch session", err)
}

func (t tx) SetSessionMode(ctx context.Context, id uuid.UUID, mode string) error {
	_, err := t.Exec(ctx, `UPDATE sessions SET mode = $2 WHERE id = $1`, id, mode)
	return wrap("set session mode", err)
}

func (t tx) EndSession(ctx context.Context, id uuid.UUID, status string, endedAt time.Time, minutes int) error {
	_, err := t.Exec(ctx, `UPDATE sessions SET status = $2, ended_at = $3, minutes = $4 WHERE id = $1`, id, status, endedAt, minutes)
	return wrap("end session", err)
}

func (t tx) OpenSessionsIdleSince(ctx context.Context, userID uuid.UUID, before time.Time) ([]store.Session, error) {
	rows, err := t.Query(ctx, `SELECT `+sessionColumns+` FROM sessions
		WHERE user_id = $1 AND status = 'open' AND last_activity_at < $2`, userID, before)
	if err != nil {
		return nil, wrap("idle sessions", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.Session, error) { return scanSession(r) })
	return out, wrap("idle sessions", err)
}

func (t tx) PracticeDays(ctx context.Context, userID uuid.UUID) ([]domain.Date, error) {
	rows, err := t.Query(ctx, `SELECT DISTINCT s.local_date::text FROM sessions s
		WHERE s.user_id = $1 AND (
			CASE WHEN s.status = 'open' THEN floor(extract(epoch FROM s.last_activity_at - s.started_at) / 60)
			     ELSE coalesce(s.minutes, 0) END >= $2
			OR (SELECT count(*) FROM review_logs r WHERE r.user_id = $1 AND r.session_id = s.id) >= $3
			OR (SELECT count(*) FROM words w WHERE w.user_id = $1 AND w.first_session_id = s.id) >= $4)
		ORDER BY 1`, userID, store.PracticeMinutes, store.PracticeReviews, store.PracticeWords)
	if err != nil {
		return nil, wrap("practice days", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (domain.Date, error) {
		var s string
		if err := r.Scan(&s); err != nil {
			return domain.Date{}, err
		}
		return domain.ParseDate(s)
	})
	return out, wrap("practice days", err)
}

func nullInt(n int) *int {
	if n == 0 {
		return nil
	}
	return &n
}
