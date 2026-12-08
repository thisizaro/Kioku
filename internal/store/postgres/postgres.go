// Package postgres implements the store on PostgreSQL. It is the only package that imports pgx.
package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"strings"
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

// practiceCondition says whether session s counts toward a streak (ARCHITECTURE 9.6). It
// uses only s, so it can be added to any query on sessions s.
var practiceCondition = fmt.Sprintf(`(
	CASE WHEN s.status = 'open' THEN ceil(extract(epoch FROM s.last_activity_at - s.started_at) / 60)
	     ELSE coalesce(s.minutes, 0) END >= %d
	OR (SELECT count(*) FROM review_logs r WHERE r.user_id = s.user_id AND r.session_id = s.id) >= %d
	OR (SELECT count(*) FROM words w WHERE w.user_id = s.user_id AND w.first_session_id = s.id) >= %d)`,
	store.PracticeMinutes, store.PracticeReviews, store.PracticeWords)

// meaningfulCondition leaves out abandoned empty sessions (DEC-0038).
var meaningfulCondition = `(s.summary IS NOT NULL OR ` + practiceCondition + `)`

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
	_, err := t.Exec(ctx, `INSERT INTO sessions (id, user_id, status, mode, started_at, last_activity_at, ended_at, local_date, minutes, plan_unit_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8::date, $9, $10)`,
		s.ID, s.UserID, s.Status, s.Mode, s.StartedAt, s.LastActivityAt, nullTime(s.EndedAt), s.LocalDate.String(), nullInt(s.Minutes), nullUUID(s.PlanUnitID))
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
		WHERE s.user_id = $1 AND `+practiceCondition+`
		ORDER BY 1`, userID)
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

const wordColumns = `w.id, w.user_id, w.surface, w.surface_norm, w.reading, w.reading_norm, w.meaning,
	coalesce(w.part_of_speech, ''), coalesce(w.example_ja, ''), coalesce(w.example_en, ''), w.tags::text, w.source,
	w.encounters, w.first_session_id, w.created_at, w.updated_at`

const cardColumns = `c.id, c.user_id, c.word_id, c.due, c.stability, c.difficulty, c.scheduled_days, c.reps,
	c.lapses, c.state, c.last_review, c.remaining_steps`

type scanner interface{ Scan(dest ...any) error }

func scanWord(row scanner, extra ...any) (store.Word, error) {
	var w store.Word
	var tags string
	var first *uuid.UUID
	dest := append([]any{&w.ID, &w.UserID, &w.Surface, &w.SurfaceNorm, &w.Reading, &w.ReadingNorm, &w.Meaning,
		&w.PartOfSpeech, &w.ExampleJA, &w.ExampleEN, &tags, &w.Source, &w.Encounters, &first, &w.CreatedAt, &w.UpdatedAt}, extra...)
	if err := row.Scan(dest...); err != nil {
		return store.Word{}, err
	}
	if err := json.Unmarshal([]byte(tags), &w.Tags); err != nil {
		return store.Word{}, fmt.Errorf("word tags: %w", err)
	}
	if first != nil {
		w.FirstSessionID = *first
	}
	w.CreatedAt, w.UpdatedAt = w.CreatedAt.UTC(), w.UpdatedAt.UTC()
	return w, nil
}

func cardDest(c *store.Card, last **time.Time) []any {
	return []any{&c.ID, &c.UserID, &c.WordID, &c.Due, &c.Stability, &c.Difficulty, &c.ScheduledDays, &c.Reps,
		&c.Lapses, &c.State, last, &c.RemainingSteps}
}

func (t tx) UpsertWord(ctx context.Context, w store.Word, lessonStart time.Time) (store.Word, bool, error) {
	if store.HasNUL(append([]string{w.Surface, w.SurfaceNorm, w.Reading, w.ReadingNorm, w.Meaning, w.PartOfSpeech, w.ExampleJA, w.ExampleEN}, w.Tags...)...) {
		return store.Word{}, false, store.ErrInvalidText
	}
	if w.Tags == nil {
		w.Tags = []string{}
	}
	tags, err := json.Marshal(w.Tags)
	if err != nil {
		return store.Word{}, false, fmt.Errorf("word tags: %w", err)
	}
	var inserted bool
	got, err := scanWord(t.QueryRow(ctx, `INSERT INTO words AS w (id, user_id, surface, surface_norm, reading, reading_norm,
			meaning, part_of_speech, example_ja, example_en, tags, source, encounters, first_session_id, created_at, updated_at, plan_unit_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::jsonb, $12, $13, $14, $15, $16, $18)
		ON CONFLICT (user_id, surface_norm) DO UPDATE SET
			encounters = w.encounters + CASE WHEN w.first_session_id IS DISTINCT FROM EXCLUDED.first_session_id
				AND w.updated_at < $17 THEN 1 ELSE 0 END,
			part_of_speech = coalesce(w.part_of_speech, EXCLUDED.part_of_speech),
			example_ja = coalesce(w.example_ja, EXCLUDED.example_ja),
			example_en = coalesce(w.example_en, EXCLUDED.example_en),
			updated_at = EXCLUDED.updated_at
		RETURNING `+wordColumns+`, (xmax = 0)`,
		w.ID, w.UserID, w.Surface, w.SurfaceNorm, w.Reading, w.ReadingNorm, w.Meaning, nullStr(w.PartOfSpeech),
		nullStr(w.ExampleJA), nullStr(w.ExampleEN), string(tags), w.Source, w.Encounters, nullUUID(w.FirstSessionID),
		w.CreatedAt, w.UpdatedAt, lessonStart, nullUUID(w.PlanUnitID)), &inserted)
	if err != nil {
		return store.Word{}, false, wrap("upsert word", err)
	}
	return got, inserted, nil
}

func (t tx) CreateCard(ctx context.Context, c store.Card) error {
	tag, err := t.Exec(ctx, `INSERT INTO cards (id, user_id, word_id, due, stability, difficulty, scheduled_days, reps,
			lapses, state, last_review, remaining_steps)
		SELECT $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12 FROM words WHERE id = $3 AND user_id = $2`,
		c.ID, c.UserID, c.WordID, c.Due, c.Stability, c.Difficulty, c.ScheduledDays, c.Reps, c.Lapses, c.State,
		nullTime(c.LastReview), c.RemainingSteps)
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("create card: %w", store.ErrNotFound) // the word is missing or another user's
	}
	return wrap("create card", err)
}

func (t tx) WordCard(ctx context.Context, userID uuid.UUID, surfaceNorm string) (store.WordCard, error) {
	var wc store.WordCard
	var last *time.Time
	w, err := scanWord(t.QueryRow(ctx, `SELECT `+wordColumns+`, `+cardColumns+`
		FROM words w JOIN cards c ON c.word_id = w.id
		WHERE w.user_id = $1 AND w.surface_norm = $2 FOR UPDATE OF c`, userID, surfaceNorm), cardDest(&wc.Card, &last)...)
	if err != nil {
		return store.WordCard{}, wrap("find word", err)
	}
	wc.Word = w
	wc.Card.Due, wc.Card.LastReview = wc.Card.Due.UTC(), fromNull(last)
	return wc, nil
}

func (t tx) UpdateCard(ctx context.Context, c store.Card) error {
	_, err := t.Exec(ctx, `UPDATE cards SET due = $2, stability = $3, difficulty = $4, scheduled_days = $5, reps = $6,
		lapses = $7, state = $8, last_review = $9, remaining_steps = $10 WHERE id = $1`,
		c.ID, c.Due, c.Stability, c.Difficulty, c.ScheduledDays, c.Reps, c.Lapses, c.State, nullTime(c.LastReview), c.RemainingSteps)
	return wrap("update card", err)
}

func (t tx) CreateReviewLog(ctx context.Context, l store.ReviewLog) error {
	_, err := t.Exec(ctx, `INSERT INTO review_logs (id, user_id, card_id, session_id, result, mode, rating, note,
			answer, reviewed_at, state, due, stability, difficulty, scheduled_days, remaining_steps)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16)`,
		l.ID, l.UserID, l.CardID, nullUUID(l.SessionID), l.Result, l.Mode, l.Rating, nullStr(l.Note), nullStr(l.Answer), l.ReviewedAt,
		l.State, l.Due, l.Stability, l.Difficulty, l.ScheduledDays, l.RemainingSteps)
	return wrap("record review", err)
}

func (t tx) LastResults(ctx context.Context, cardIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	ids := make([]string, len(cardIDs))
	for i, id := range cardIDs {
		ids[i] = id.String() // text in exec mode, cast in SQL
	}
	rows, err := t.Query(ctx, `SELECT DISTINCT ON (card_id) card_id, result FROM review_logs
		WHERE card_id = ANY($1::uuid[]) ORDER BY card_id, reviewed_at DESC`, ids)
	if err != nil {
		return nil, wrap("last results", err)
	}
	out := map[uuid.UUID]string{}
	defer rows.Close()
	for rows.Next() {
		var id uuid.UUID
		var r string
		if err := rows.Scan(&id, &r); err != nil {
			return nil, wrap("last results", err)
		}
		out[id] = r
	}
	return out, wrap("last results", rows.Err())
}

func (t tx) LatestClosedSession(ctx context.Context, userID uuid.UUID) (store.Session, error) {
	s, err := scanSession(t.QueryRow(ctx, `SELECT `+sessionColumns+` FROM sessions
		WHERE user_id = $1 AND status = 'closed' ORDER BY ended_at DESC LIMIT 1`, userID))
	return s, wrap("latest closed session", err)
}

func (t tx) SearchWords(ctx context.Context, userID uuid.UUID, q store.WordQuery, limit int) ([]store.WordCard, int, error) {
	if store.HasNUL(append([]string{q.Surface, q.Meaning}, q.Readings...)...) {
		return nil, 0, store.ErrInvalidText
	}
	var total int
	if err := t.QueryRow(ctx, `SELECT count(*) FROM words WHERE user_id = $1`, userID).Scan(&total); err != nil {
		return nil, 0, wrap("count words", err)
	}
	rows, err := t.Query(ctx, `SELECT `+wordColumns+`, `+cardColumns+`
		FROM words w JOIN cards c ON c.word_id = w.id
		WHERE w.user_id = $1 AND ((w.surface_norm = $2 AND $2 <> '') OR w.reading_norm = ANY($3::text[])
			OR ($4 <> '' AND w.meaning ILIKE '%' || $4 || '%' ESCAPE '\'))
		ORDER BY (w.surface_norm = $2 OR w.reading_norm = ANY($3::text[])) DESC, w.surface COLLATE "C"
		LIMIT $5`, userID, q.Surface, nonNil(q.Readings), escapeLike(q.Meaning), max(limit, 0))
	if err != nil {
		return nil, 0, wrap("search words", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.WordCard, error) {
		var wc store.WordCard
		var last *time.Time
		w, err := scanWord(r, cardDest(&wc.Card, &last)...)
		wc.Word, wc.Card.Due, wc.Card.LastReview = w, wc.Card.Due.UTC(), fromNull(last)
		return wc, err
	})
	return out, total, wrap("search words", err)
}

// escapeLike makes % and _ match themselves in ILIKE.
func escapeLike(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}

func nullStr(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func nullUUID(id uuid.UUID) *uuid.UUID {
	if id == uuid.Nil {
		return nil
	}
	return &id
}

func nonNil(s []string) []string {
	if s == nil {
		return []string{}
	}
	return s
}

func (t tx) Profile(ctx context.Context, userID uuid.UUID) (store.Profile, error) {
	p := store.Profile{UserID: userID}
	var deadline *string
	var onboarded *time.Time
	var interests, quirks string
	err := t.QueryRow(ctx, `SELECT native_language, coalesce(level, ''), coalesce(goal, ''), goal_deadline::text, romaji,
			teaching_notes, interests::text, transcription_quirks::text, review_cap_text, review_cap_voice, onboarded_at
		FROM learner_profiles WHERE user_id = $1`, userID).
		Scan(&p.NativeLanguage, &p.Level, &p.Goal, &deadline, &p.Romaji, &p.TeachingNotes, &interests, &quirks,
			&p.ReviewCapText, &p.ReviewCapVoice, &onboarded)
	if err != nil {
		return store.Profile{}, wrap("profile", err)
	}
	if deadline != nil {
		if p.GoalDeadline, err = domain.ParseDate(*deadline); err != nil {
			return store.Profile{}, fmt.Errorf("profile deadline: %w", err)
		}
	}
	if err := json.Unmarshal([]byte(interests), &p.Interests); err != nil {
		return store.Profile{}, fmt.Errorf("profile interests: %w", err)
	}
	if err := json.Unmarshal([]byte(quirks), &p.Quirks); err != nil {
		return store.Profile{}, fmt.Errorf("profile quirks: %w", err)
	}
	p.OnboardedAt = fromNull(onboarded)
	return p, nil
}

func (t tx) SetSessionNotes(ctx context.Context, id uuid.UUID, n store.SessionNotes) error {
	if store.HasNUL(append([]string{n.Summary, n.NextPlan}, n.GoodSentences...)...) {
		return store.ErrInvalidText
	}
	good, err := json.Marshal(nonNil(n.GoodSentences))
	if err != nil {
		return fmt.Errorf("good sentences: %w", err)
	}
	var stretch *float64
	if n.LongestJPStretchMin > 0 {
		stretch = &n.LongestJPStretchMin
	}
	var switches *int
	if n.EnglishSwitches >= 0 {
		switches = &n.EnglishSwitches
	}
	_, err = t.Exec(ctx, `UPDATE sessions SET summary = coalesce($2, summary), next_plan = coalesce($3, next_plan),
		good_sentences = CASE WHEN $4::jsonb = '[]'::jsonb THEN good_sentences ELSE $4::jsonb END,
		longest_jp_stretch_min = coalesce($5, longest_jp_stretch_min), english_switches = coalesce($6, english_switches)
		WHERE id = $1`,
		id, nullStr(n.Summary), nullStr(n.NextPlan), string(good), stretch, switches)
	return wrap("session notes", err)
}

func (t tx) LastFinishedSession(ctx context.Context, userID, except uuid.UUID) (store.Session, store.SessionNotes, error) {
	var n store.SessionNotes
	var good string
	var stretch *float64
	var switches *int
	row := t.QueryRow(ctx, `SELECT `+sessionColumns+`, coalesce(summary, ''), coalesce(next_plan, ''), good_sentences::text,
			longest_jp_stretch_min::float8, english_switches
		FROM sessions s WHERE user_id = $1 AND id <> $2 AND status <> 'open' AND `+meaningfulCondition+`
		ORDER BY ended_at DESC LIMIT 1`, userID, except)
	var s store.Session
	var ended *time.Time
	var day string
	err := row.Scan(&s.ID, &s.UserID, &s.Status, &s.Mode, &s.StartedAt, &s.LastActivityAt, &ended, &day, &s.Minutes,
		&n.Summary, &n.NextPlan, &good, &stretch, &switches)
	if err != nil {
		return store.Session{}, store.SessionNotes{}, wrap("last session", err)
	}
	if s.LocalDate, err = domain.ParseDate(day); err != nil {
		return store.Session{}, store.SessionNotes{}, fmt.Errorf("session date: %w", err)
	}
	s.StartedAt, s.LastActivityAt, s.EndedAt = s.StartedAt.UTC(), s.LastActivityAt.UTC(), fromNull(ended)
	if err := json.Unmarshal([]byte(good), &n.GoodSentences); err != nil {
		return store.Session{}, store.SessionNotes{}, fmt.Errorf("good sentences: %w", err)
	}
	n.EnglishSwitches = -1
	if switches != nil {
		n.EnglishSwitches = *switches
	}
	if stretch != nil {
		n.LongestJPStretchMin = *stretch
	}
	return s, n, nil
}

func (t tx) DueCards(ctx context.Context, userID uuid.UUID, before time.Time, limit int) ([]store.WordCard, int, error) {
	var total int
	err := t.QueryRow(ctx, `SELECT count(*) FROM cards WHERE user_id = $1 AND NOT suspended AND due < $2`, userID, before).Scan(&total)
	if err != nil {
		return nil, 0, wrap("count due", err)
	}
	rows, err := t.Query(ctx, `SELECT `+wordColumns+`, `+cardColumns+`
		FROM cards c JOIN words w ON w.id = c.word_id
		WHERE c.user_id = $1 AND NOT c.suspended AND c.due < $2 ORDER BY c.due, c.id LIMIT $3`, userID, before, max(limit, 0))
	if err != nil {
		return nil, 0, wrap("due cards", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.WordCard, error) {
		var wc store.WordCard
		var last *time.Time
		w, err := scanWord(r, cardDest(&wc.Card, &last)...)
		wc.Word, wc.Card.Due, wc.Card.LastReview = w, wc.Card.Due.UTC(), fromNull(last)
		return wc, err
	})
	return out, total, wrap("due cards", err)
}

func (t tx) Stats(ctx context.Context, userID uuid.UUID, matureStability float64, since time.Time) (store.Stats, error) {
	var s store.Stats
	err := t.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM words WHERE user_id = $1),
			(SELECT count(*) FROM cards WHERE user_id = $1 AND state = 2 AND stability >= $2),
			(SELECT count(*) FROM sessions s WHERE user_id = $1 AND status <> 'open' AND `+meaningfulCondition+`),
			(SELECT coalesce(sum(minutes), 0) FROM sessions WHERE user_id = $1 AND status <> 'open' AND started_at >= $3)`,
		userID, matureStability, since).Scan(&s.Words, &s.MatureWords, &s.Sessions, &s.MinutesSince)
	return s, wrap("stats", err)
}

const mistakeColumns = `id, user_id, pattern_key, category, description, coalesce(example_wrong, ''), coalesce(example_right, ''),
	error_count, correct_streak, relapses, status, first_seen_at, last_seen_at, last_correct_at, last_correct_session_id`

func scanMistake(row scanner) (store.MistakePattern, error) {
	var p store.MistakePattern
	var lastCorrect *time.Time
	var lastSession *uuid.UUID
	err := row.Scan(&p.ID, &p.UserID, &p.Key, &p.Category, &p.Description, &p.ExampleWrong, &p.ExampleRight,
		&p.Errors, &p.Streak, &p.Relapses, &p.Status, &p.FirstSeenAt, &p.LastSeenAt, &lastCorrect, &lastSession)
	p.FirstSeenAt, p.LastSeenAt = p.FirstSeenAt.UTC(), p.LastSeenAt.UTC()
	p.LastCorrectAt = fromNull(lastCorrect).UTC()
	if lastSession != nil {
		p.LastCorrectSessionID = *lastSession
	}
	return p, err
}

func (t tx) MistakePattern(ctx context.Context, userID uuid.UUID, key string) (store.MistakePattern, error) {
	p, err := scanMistake(t.QueryRow(ctx, `SELECT `+mistakeColumns+` FROM mistake_patterns
		WHERE user_id = $1 AND pattern_key = $2 FOR UPDATE`, userID, key))
	if err != nil {
		return store.MistakePattern{}, wrap("find mistake", err)
	}
	return p, nil
}

func (t tx) SaveMistakePattern(ctx context.Context, p store.MistakePattern) error {
	if store.HasNUL(p.Key, p.Category, p.Description, p.ExampleWrong, p.ExampleRight) {
		return store.ErrInvalidText
	}
	_, err := t.Exec(ctx, `INSERT INTO mistake_patterns (id, user_id, pattern_key, category, description, example_wrong,
			example_right, error_count, correct_streak, relapses, status, first_seen_at, last_seen_at,
			last_correct_at, last_correct_session_id)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15)
		ON CONFLICT (id) DO UPDATE SET category = EXCLUDED.category, description = EXCLUDED.description,
			example_wrong = EXCLUDED.example_wrong, example_right = EXCLUDED.example_right, error_count = EXCLUDED.error_count,
			correct_streak = EXCLUDED.correct_streak, relapses = EXCLUDED.relapses, status = EXCLUDED.status,
			last_seen_at = EXCLUDED.last_seen_at, last_correct_at = EXCLUDED.last_correct_at,
			last_correct_session_id = EXCLUDED.last_correct_session_id
		WHERE mistake_patterns.user_id = EXCLUDED.user_id`,
		p.ID, p.UserID, p.Key, p.Category, p.Description, nullStr(p.ExampleWrong), nullStr(p.ExampleRight),
		p.Errors, p.Streak, p.Relapses, p.Status, p.FirstSeenAt, p.LastSeenAt,
		nullTime(p.LastCorrectAt), nullUUID(p.LastCorrectSessionID))
	return wrap("save mistake", err)
}

func (t tx) SessionErrorWrongs(ctx context.Context, sessionID, patternID uuid.UUID) ([]string, error) {
	rows, err := t.Query(ctx, `SELECT wrong FROM mistake_events
		WHERE session_id = $1 AND pattern_id = $2 AND kind = 'error' AND wrong IS NOT NULL ORDER BY wrong`, sessionID, patternID)
	if err != nil {
		return nil, wrap("session error wrongs", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	return out, wrap("session error wrongs", err)
}

func (t tx) CreateMistakeEvent(ctx context.Context, e store.MistakeEvent) error {
	if store.HasNUL(e.Wrong, e.Right) {
		return store.ErrInvalidText
	}
	_, err := t.Exec(ctx, `INSERT INTO mistake_events (id, pattern_id, session_id, kind, wrong, "right", created_at)
		VALUES ($1, $2, $3, $4, $5, $6, $7)`,
		e.ID, e.PatternID, nullUUID(e.SessionID), e.Kind, nullStr(e.Wrong), nullStr(e.Right), e.CreatedAt)
	return wrap("record mistake", err)
}

func (t tx) FocusMistakes(ctx context.Context, userID uuid.UUID, limit int) ([]store.MistakePattern, error) {
	rows, err := t.Query(ctx, `SELECT `+mistakeColumns+` FROM mistake_patterns
		WHERE user_id = $1 AND status <> 'fixed'
		ORDER BY (status = 'active') DESC, last_seen_at DESC, error_count DESC, pattern_key COLLATE "C"
		LIMIT $2`, userID, max(limit, 0))
	if err != nil {
		return nil, wrap("focus mistakes", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.MistakePattern, error) { return scanMistake(r) })
	return out, wrap("focus mistakes", err)
}

func (t tx) PatternKeys(ctx context.Context, userID uuid.UUID, limit int) ([]string, error) {
	rows, err := t.Query(ctx, `SELECT pattern_key FROM mistake_patterns WHERE user_id = $1
		ORDER BY status = 'fixed', last_seen_at DESC, pattern_key COLLATE "C" LIMIT $2`, userID, max(limit, 0))
	if err != nil {
		return nil, wrap("pattern keys", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if out == nil {
		out = []string{}
	}
	return out, wrap("pattern keys", err)
}

func (t tx) SaveProfile(ctx context.Context, p store.Profile, at time.Time) error {
	if store.HasNUL(append(append([]string{p.Level, p.Goal, p.TeachingNotes, p.NativeLanguage}, p.Interests...), p.Quirks...)...) {
		return store.ErrInvalidText
	}
	interests, err := json.Marshal(nonNil(p.Interests))
	if err != nil {
		return fmt.Errorf("interests: %w", err)
	}
	quirks, err := json.Marshal(nonNil(p.Quirks))
	if err != nil {
		return fmt.Errorf("quirks: %w", err)
	}
	var deadline *string
	if p.GoalDeadline != (domain.Date{}) {
		d := p.GoalDeadline.String()
		deadline = &d
	}
	tag, err := t.Exec(ctx, `UPDATE learner_profiles SET native_language = $2, level = $3, goal = $4, goal_deadline = $5::date,
		romaji = $6, teaching_notes = $7, interests = $8::jsonb, transcription_quirks = $9::jsonb, review_cap_text = $10,
		review_cap_voice = $11, onboarded_at = $12, updated_at = $13 WHERE user_id = $1`,
		p.UserID, p.NativeLanguage, nullStr(p.Level), nullStr(p.Goal), deadline, p.Romaji, p.TeachingNotes, string(interests),
		string(quirks), p.ReviewCapText, p.ReviewCapVoice, nullTime(p.OnboardedAt), at)
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("save profile: %w", store.ErrNotFound)
	}
	return wrap("save profile", err)
}

func (t tx) UpdateUser(ctx context.Context, u store.User) error {
	if store.HasNUL(u.DisplayName, u.Timezone) {
		return store.ErrInvalidText
	}
	tag, err := t.Exec(ctx, `UPDATE users SET display_name = $2, timezone = $3 WHERE id = $1`, u.ID, u.DisplayName, u.Timezone)
	if err == nil && tag.RowsAffected() == 0 {
		return fmt.Errorf("update user: %w", store.ErrNotFound)
	}
	return wrap("update user", err)
}

func (t tx) ActivePlan(ctx context.Context, userID uuid.UUID) (store.Plan, []store.Unit, error) {
	p := store.Plan{UserID: userID}
	var start string
	err := t.QueryRow(ctx, `SELECT id, title, goal, start_date::text, status, created_at FROM course_plans
		WHERE user_id = $1 AND status = 'active'`, userID).Scan(&p.ID, &p.Title, &p.Goal, &start, &p.Status, &p.CreatedAt)
	if err != nil {
		return store.Plan{}, nil, wrap("active plan", err)
	}
	if p.StartDate, err = domain.ParseDate(start); err != nil {
		return store.Plan{}, nil, fmt.Errorf("plan start: %w", err)
	}
	p.CreatedAt = p.CreatedAt.UTC()
	rows, err := t.Query(ctx, `SELECT id, week, situation, grammar_points::text, target_words, can_do, checkpoint, status, completed_at
		FROM plan_units WHERE plan_id = $1 ORDER BY week`, p.ID)
	if err != nil {
		return store.Plan{}, nil, wrap("plan units", err)
	}
	units, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.Unit, error) {
		u := store.Unit{PlanID: p.ID}
		var grammar string
		var done *time.Time
		if err := r.Scan(&u.ID, &u.Week, &u.Situation, &grammar, &u.TargetWords, &u.CanDo, &u.Checkpoint, &u.Status, &done); err != nil {
			return store.Unit{}, err
		}
		u.CompletedAt = fromNull(done)
		return u, json.Unmarshal([]byte(grammar), &u.GrammarPoints)
	})
	return p, units, wrap("plan units", err)
}

func (t tx) CreatePlan(ctx context.Context, p store.Plan, units []store.Unit) error {
	if store.HasNUL(p.Title, p.Goal) {
		return store.ErrInvalidText
	}
	_, err := t.Exec(ctx, `INSERT INTO course_plans (id, user_id, title, goal, start_date, status, created_at)
		VALUES ($1, $2, $3, $4, $5::date, $6, $7)`, p.ID, p.UserID, p.Title, p.Goal, p.StartDate.String(), p.Status, p.CreatedAt)
	if err != nil {
		return wrap("create plan", err)
	}
	for _, u := range units {
		if store.HasNUL(append([]string{u.Situation, u.CanDo, u.Checkpoint}, u.GrammarPoints...)...) {
			return store.ErrInvalidText
		}
		grammar, err := json.Marshal(nonNil(u.GrammarPoints))
		if err != nil {
			return fmt.Errorf("grammar points: %w", err)
		}
		if _, err := t.Exec(ctx, `INSERT INTO plan_units (id, plan_id, week, situation, grammar_points, target_words, can_do,
				checkpoint, status, completed_at) VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7, $8, $9, $10)`,
			u.ID, p.ID, u.Week, u.Situation, string(grammar), u.TargetWords, u.CanDo, u.Checkpoint, u.Status, nullTime(u.CompletedAt)); err != nil {
			return wrap("create unit", err)
		}
	}
	return nil
}

func (t tx) ArchivePlan(ctx context.Context, userID, planID uuid.UUID) error {
	_, err := t.Exec(ctx, `UPDATE course_plans SET status = 'archived' WHERE id = $1 AND user_id = $2`, planID, userID)
	return wrap("archive plan", err)
}

func (t tx) SetUnitStatus(ctx context.Context, unitID uuid.UUID, status string, completedAt time.Time) error {
	_, err := t.Exec(ctx, `UPDATE plan_units SET status = $2, completed_at = $3 WHERE id = $1`, unitID, status, nullTime(completedAt))
	return wrap("unit status", err)
}

func (t tx) UnitWords(ctx context.Context, unitID uuid.UUID) (int, error) {
	var n int
	err := t.QueryRow(ctx, `SELECT count(*) FROM words WHERE plan_unit_id = $1`, unitID).Scan(&n)
	return n, wrap("unit words", err)
}

func (t tx) SessionRows(ctx context.Context, userID uuid.UUID, from, to domain.Date) ([]store.SessionRow, error) {
	rows, err := t.Query(ctx, `SELECT `+sessionColumns+`, coalesce(summary, ''), coalesce(next_plan, ''), good_sentences::text,
			longest_jp_stretch_min::float8, english_switches
		FROM sessions WHERE user_id = $1 AND status <> 'open' AND local_date BETWEEN $2::date AND $3::date
		ORDER BY started_at, id`, userID, from.String(), to.String())
	if err != nil {
		return nil, wrap("session rows", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.SessionRow, error) {
		var row store.SessionRow
		s, n := &row.Session, &row.Notes
		var ended *time.Time
		var day, good string
		var stretch *float64
		var switches *int
		if err := r.Scan(&s.ID, &s.UserID, &s.Status, &s.Mode, &s.StartedAt, &s.LastActivityAt, &ended, &day, &s.Minutes,
			&n.Summary, &n.NextPlan, &good, &stretch, &switches); err != nil {
			return row, err
		}
		d, err := domain.ParseDate(day)
		if err != nil {
			return row, err
		}
		s.LocalDate, s.StartedAt, s.LastActivityAt, s.EndedAt = d, s.StartedAt.UTC(), s.LastActivityAt.UTC(), fromNull(ended)
		n.EnglishSwitches = -1
		if switches != nil {
			n.EnglishSwitches = *switches
		}
		if stretch != nil {
			n.LongestJPStretchMin = *stretch
		}
		return row, json.Unmarshal([]byte(good), &n.GoodSentences)
	})
	return out, wrap("session rows", err)
}

func (t tx) ReviewTally(ctx context.Context, userID uuid.UUID, since time.Time) (store.ReviewTally, error) {
	var r store.ReviewTally
	err := t.QueryRow(ctx, `SELECT count(*), count(*) FILTER (WHERE result = 'recalled'),
			count(*) FILTER (WHERE result = 'recalled_with_hint'), count(answer)
		FROM review_logs WHERE user_id = $1 AND reviewed_at >= $2`, userID, since).Scan(&r.Count, &r.Recalled, &r.Hinted, &r.Answered)
	return r, wrap("review tally", err)
}

func (t tx) AnsweredReviews(ctx context.Context, userID uuid.UUID, since time.Time, limit int) ([]store.AnsweredReview, error) {
	rows, err := t.Query(ctx, `SELECT w.surface, r.answer, r.result, r.reviewed_at, r.session_id
		FROM review_logs r JOIN cards c ON c.id = r.card_id JOIN words w ON w.id = c.word_id
		WHERE r.user_id = $1 AND r.reviewed_at >= $2 AND r.answer IS NOT NULL
		ORDER BY r.reviewed_at DESC, r.id LIMIT $3`, userID, since, limit)
	if err != nil {
		return nil, wrap("answered reviews", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.AnsweredReview, error) {
		var a store.AnsweredReview
		err := r.Scan(&a.Word, &a.Answer, &a.Result, &a.ReviewedAt, &a.SessionID)
		a.ReviewedAt = a.ReviewedAt.UTC()
		return a, err
	})
	return out, wrap("answered reviews", err)
}

func (t tx) SessionActivity(ctx context.Context, sessionID uuid.UUID) (store.SessionActivity, error) {
	var a store.SessionActivity
	err := t.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM words WHERE first_session_id = $1),
			(SELECT count(*) FROM review_logs WHERE session_id = $1),
			(SELECT count(*) FROM mistake_events WHERE session_id = $1 AND kind = 'error')`,
		sessionID).Scan(&a.Words, &a.Reviews, &a.Mistakes)
	return a, wrap("session activity", err)
}

func (t tx) WordTally(ctx context.Context, userID uuid.UUID, since time.Time, matureStability float64) (store.WordTally, error) {
	var w store.WordTally
	err := t.QueryRow(ctx, `SELECT
			(SELECT count(*) FROM words WHERE user_id = $1),
			(SELECT count(*) FROM words WHERE user_id = $1 AND created_at >= $2),
			(SELECT count(*) FROM cards WHERE user_id = $1 AND state = 2 AND stability >= $3),
			(SELECT count(*) FROM cards WHERE user_id = $1 AND state IN (1, 3))`,
		userID, since, matureStability).Scan(&w.Total, &w.AddedSince, &w.Mature, &w.Learning)
	return w, wrap("word tally", err)
}

func (t tx) MistakeTally(ctx context.Context, userID uuid.UUID, since time.Time) (int, int, error) {
	var open, fixed int
	err := t.QueryRow(ctx, `SELECT count(*) FILTER (WHERE status <> 'fixed'),
			count(*) FILTER (WHERE status = 'fixed' AND last_seen_at >= $2)
		FROM mistake_patterns WHERE user_id = $1`, userID, since).Scan(&open, &fixed)
	return open, fixed, wrap("mistake tally", err)
}

func (t tx) ListWords(ctx context.Context, userID uuid.UUID, f store.WordFilter, limit int) ([]store.WordCard, int, error) {
	where, order := "TRUE", "w.created_at DESC, w.id"
	switch f.Kind {
	case "due":
		where, order = "NOT c.suspended AND c.due < $2", "c.due, c.id"
	case "learning":
		where = "c.state IN (1, 3)"
	case "mature":
		where = "c.state = 2 AND c.stability >= $3"
	case "lapsed":
		where = "c.lapses > 0"
	}
	// where and order are chosen from the constants above, never from input.
	from := ` FROM words w JOIN cards c ON c.word_id = w.id WHERE w.user_id = $1 AND ($2::timestamptz IS NOT NULL) AND ($3::float8 IS NOT NULL) AND ` + where
	var n int
	if err := t.QueryRow(ctx, `SELECT count(*)`+from, userID, f.DueBefore, f.MatureStability).Scan(&n); err != nil {
		return nil, 0, wrap("count words", err)
	}
	rows, err := t.Query(ctx, `SELECT `+wordColumns+`, `+cardColumns+from+` ORDER BY `+order+` LIMIT $4`,
		userID, f.DueBefore, f.MatureStability, max(limit, 0))
	if err != nil {
		return nil, 0, wrap("list words", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.WordCard, error) {
		var wc store.WordCard
		var last *time.Time
		w, err := scanWord(r, cardDest(&wc.Card, &last)...)
		wc.Word, wc.Card.Due, wc.Card.LastReview = w, wc.Card.Due.UTC(), fromNull(last)
		return wc, err
	})
	return out, n, wrap("list words", err)
}

func (t tx) ListMistakes(ctx context.Context, userID uuid.UUID, limit int) ([]store.MistakePattern, error) {
	rows, err := t.Query(ctx, `SELECT `+mistakeColumns+` FROM mistake_patterns WHERE user_id = $1
		ORDER BY CASE status WHEN 'active' THEN 0 WHEN 'improving' THEN 1 ELSE 2 END, last_seen_at DESC, pattern_key COLLATE "C"
		LIMIT $2`, userID, max(limit, 0))
	if err != nil {
		return nil, wrap("list mistakes", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.MistakePattern, error) { return scanMistake(r) })
	return out, wrap("list mistakes", err)
}
