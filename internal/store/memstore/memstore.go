// Package memstore is an in-memory store for fast tests. Transactions run one at a time.
package memstore

import (
	"cmp"
	"context"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
)

type state struct {
	users    map[uuid.UUID]store.User
	profiles map[uuid.UUID]store.Profile
	notes    map[uuid.UUID]store.SessionNotes
	tokens   map[uuid.UUID]store.Token
	sessions map[uuid.UUID]store.Session
	words    map[uuid.UUID]store.Word
	cards    map[uuid.UUID]store.Card
	logs     map[uuid.UUID]store.ReviewLog
	mistakes map[uuid.UUID]store.MistakePattern
	events   map[uuid.UUID]store.MistakeEvent
	plans    map[uuid.UUID]store.Plan
	units    map[uuid.UUID]store.Unit
	unitOf   map[uuid.UUID]uuid.UUID // word id to the unit current when it was added
}

func (s state) clone() state {
	return state{users: maps.Clone(s.users), profiles: maps.Clone(s.profiles), notes: maps.Clone(s.notes), tokens: maps.Clone(s.tokens), sessions: maps.Clone(s.sessions), words: maps.Clone(s.words), cards: maps.Clone(s.cards), logs: maps.Clone(s.logs), mistakes: maps.Clone(s.mistakes), events: maps.Clone(s.events), plans: maps.Clone(s.plans), units: maps.Clone(s.units), unitOf: maps.Clone(s.unitOf)}
}

// DB implements store.DB.
type DB struct {
	mu   sync.Mutex
	data state
}

// New returns an empty store.
func New() *DB {
	return &DB{data: state{users: map[uuid.UUID]store.User{}, profiles: map[uuid.UUID]store.Profile{}, notes: map[uuid.UUID]store.SessionNotes{}, tokens: map[uuid.UUID]store.Token{}, sessions: map[uuid.UUID]store.Session{}, words: map[uuid.UUID]store.Word{}, cards: map[uuid.UUID]store.Card{}, logs: map[uuid.UUID]store.ReviewLog{}, mistakes: map[uuid.UUID]store.MistakePattern{}, events: map[uuid.UUID]store.MistakeEvent{}, plans: map[uuid.UUID]store.Plan{}, units: map[uuid.UUID]store.Unit{}, unitOf: map[uuid.UUID]uuid.UUID{}}}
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
	if _, taken := t.data.profiles[userID]; taken {
		return t.fail(store.ErrDuplicate)
	}
	t.data.profiles[userID] = store.Profile{UserID: userID, NativeLanguage: "English", Romaji: true,
		Interests: []string{}, Quirks: []string{}, ReviewCapText: 15, ReviewCapVoice: 10}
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
	s.PlanUnitID = uuid.Nil // written, not read back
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

// practice reports whether a session counts toward a streak (ARCHITECTURE 9.6).
func (t *tx) practice(s store.Session) bool {
	minutes := s.Minutes
	if s.Status == store.SessionOpen {
		minutes = int(math.Ceil(s.LastActivityAt.Sub(s.StartedAt).Minutes()))
	}
	reviews, words := 0, 0
	for _, l := range t.data.logs {
		if l.SessionID == s.ID {
			reviews++
		}
	}
	for _, w := range t.data.words {
		if w.FirstSessionID == s.ID {
			words++
		}
	}
	return minutes >= store.PracticeMinutes || reviews >= store.PracticeReviews || words >= store.PracticeWords
}

// meaningful reports whether a finished session is worth reporting: saved with a summary, or
// long enough to be practice. An abandoned empty session is not (DEC-0038).
func (t *tx) meaningful(s store.Session) bool {
	return t.data.notes[s.ID].Summary != "" || t.practice(s)
}

// PracticeDays implements store.Tx.
func (t *tx) PracticeDays(ctx context.Context, userID uuid.UUID) ([]domain.Date, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	var out []domain.Date
	for _, s := range t.data.sessions {
		if s.UserID == userID && t.practice(s) && !slices.Contains(out, s.LocalDate) {
			out = append(out, s.LocalDate)
		}
	}
	slices.SortFunc(out, func(a, b domain.Date) int { return a.Sub(b) })
	return out, nil
}

func (t *tx) UpsertWord(ctx context.Context, w store.Word, lessonStart time.Time) (store.Word, bool, error) {
	if err := t.check(ctx); err != nil {
		return store.Word{}, false, err
	}
	if store.HasNUL(append([]string{w.Surface, w.SurfaceNorm, w.Reading, w.ReadingNorm, w.Meaning, w.PartOfSpeech, w.ExampleJA, w.ExampleEN}, w.Tags...)...) {
		return store.Word{}, false, t.fail(store.ErrInvalidText)
	}
	if _, ok := t.data.users[w.UserID]; !ok {
		return store.Word{}, false, t.fail(store.ErrNotFound)
	}
	w.CreatedAt, w.UpdatedAt = micro(w.CreatedAt), micro(w.UpdatedAt)
	w.Tags = slices.Clone(w.Tags)
	for id, old := range t.data.words {
		if old.UserID != w.UserID || old.SurfaceNorm != w.SurfaceNorm {
			continue
		}
		if old.FirstSessionID != w.FirstSessionID && old.UpdatedAt.Before(lessonStart) {
			old.Encounters++
		}
		old.PartOfSpeech = cmp.Or(old.PartOfSpeech, w.PartOfSpeech)
		old.ExampleJA = cmp.Or(old.ExampleJA, w.ExampleJA)
		old.ExampleEN = cmp.Or(old.ExampleEN, w.ExampleEN)
		old.UpdatedAt = w.UpdatedAt
		t.data.words[id] = old
		return old, false, nil
	}
	if w.Tags == nil {
		w.Tags = []string{}
	}
	if w.PlanUnitID != uuid.Nil {
		t.data.unitOf[w.ID] = w.PlanUnitID
	}
	w.PlanUnitID = uuid.Nil // written, not read back
	t.data.words[w.ID] = w
	return w, true, nil
}

func (t *tx) CreateCard(ctx context.Context, c store.Card) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if w, ok := t.data.words[c.WordID]; !ok || w.UserID != c.UserID {
		return t.fail(store.ErrNotFound)
	}
	for _, other := range t.data.cards {
		if other.WordID == c.WordID {
			return t.fail(store.ErrDuplicate)
		}
	}
	c.Due, c.LastReview = micro(c.Due), micro(c.LastReview)
	t.data.cards[c.ID] = c
	return nil
}

func (t *tx) WordCard(ctx context.Context, userID uuid.UUID, surfaceNorm string) (store.WordCard, error) {
	if err := t.check(ctx); err != nil {
		return store.WordCard{}, err
	}
	for _, w := range t.data.words {
		if w.UserID != userID || w.SurfaceNorm != surfaceNorm {
			continue
		}
		for _, c := range t.data.cards {
			if c.WordID == w.ID {
				return store.WordCard{Word: w, Card: c}, nil
			}
		}
	}
	return store.WordCard{}, store.ErrNotFound
}

func (t *tx) UpdateCard(ctx context.Context, c store.Card) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if _, ok := t.data.cards[c.ID]; ok {
		c.Due, c.LastReview = micro(c.Due), micro(c.LastReview)
		t.data.cards[c.ID] = c
	}
	return nil
}

func (t *tx) CreateReviewLog(ctx context.Context, l store.ReviewLog) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if _, ok := t.data.cards[l.CardID]; !ok {
		return t.fail(store.ErrNotFound)
	}
	for _, other := range t.data.logs {
		if other.CardID == l.CardID && other.SessionID == l.SessionID && l.SessionID != uuid.Nil {
			return t.fail(store.ErrDuplicate)
		}
	}
	l.ReviewedAt, l.Due = micro(l.ReviewedAt), micro(l.Due)
	t.data.logs[l.ID] = l
	return nil
}

func (t *tx) LastResults(ctx context.Context, cardIDs []uuid.UUID) (map[uuid.UUID]string, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	latest := map[uuid.UUID]store.ReviewLog{}
	for _, l := range t.data.logs {
		if !slices.Contains(cardIDs, l.CardID) {
			continue
		}
		if old, ok := latest[l.CardID]; !ok || !l.ReviewedAt.Before(old.ReviewedAt) {
			latest[l.CardID] = l
		}
	}
	out := make(map[uuid.UUID]string, len(latest))
	for id, l := range latest {
		out[id] = l.Result
	}
	return out, nil
}

func (t *tx) LatestClosedSession(ctx context.Context, userID uuid.UUID) (store.Session, error) {
	if err := t.check(ctx); err != nil {
		return store.Session{}, err
	}
	var best store.Session
	for _, x := range t.data.sessions {
		if x.UserID == userID && x.Status == store.SessionClosed && (best.ID == uuid.Nil || x.EndedAt.After(best.EndedAt)) {
			best = x
		}
	}
	if best.ID == uuid.Nil {
		return store.Session{}, store.ErrNotFound
	}
	return best, nil
}

func (t *tx) SearchWords(ctx context.Context, userID uuid.UUID, q store.WordQuery, limit int) ([]store.WordCard, int, error) {
	if err := t.check(ctx); err != nil {
		return nil, 0, err
	}
	if store.HasNUL(append([]string{q.Surface, q.Meaning}, q.Readings...)...) {
		return nil, 0, t.fail(store.ErrInvalidText)
	}
	type hit struct {
		wc    store.WordCard
		exact bool
	}
	var hits []hit
	total := 0
	for _, w := range t.data.words {
		if w.UserID != userID {
			continue
		}
		total++
		exact := (q.Surface != "" && w.SurfaceNorm == q.Surface) || slices.Contains(q.Readings, w.ReadingNorm)
		meaning := q.Meaning != "" && strings.Contains(strings.ToLower(w.Meaning), strings.ToLower(q.Meaning))
		if !exact && !meaning {
			continue
		}
		for _, c := range t.data.cards {
			if c.WordID == w.ID {
				hits = append(hits, hit{store.WordCard{Word: w, Card: c}, exact})
			}
		}
	}
	slices.SortFunc(hits, func(a, b hit) int {
		if a.exact != b.exact {
			if a.exact {
				return -1
			}
			return 1
		}
		return strings.Compare(a.wc.Word.Surface, b.wc.Word.Surface)
	})
	out := make([]store.WordCard, 0, min(len(hits), max(limit, 0)))
	for _, h := range hits[:min(len(hits), max(limit, 0))] {
		out = append(out, h.wc)
	}
	return out, total, nil
}

func (t *tx) Profile(ctx context.Context, userID uuid.UUID) (store.Profile, error) {
	if err := t.check(ctx); err != nil {
		return store.Profile{}, err
	}
	p, ok := t.data.profiles[userID]
	if !ok {
		return store.Profile{}, store.ErrNotFound
	}
	p.Interests, p.Quirks = slices.Clone(p.Interests), slices.Clone(p.Quirks)
	return p, nil
}

func (t *tx) SetSessionNotes(ctx context.Context, id uuid.UUID, n store.SessionNotes) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if store.HasNUL(append([]string{n.Summary, n.NextPlan}, n.GoodSentences...)...) {
		return t.fail(store.ErrInvalidText)
	}
	if _, ok := t.data.sessions[id]; ok {
		old, had := t.data.notes[id]
		if !had {
			old = store.SessionNotes{GoodSentences: []string{}, EnglishSwitches: -1}
		}
		old.Summary, old.NextPlan = cmp.Or(n.Summary, old.Summary), cmp.Or(n.NextPlan, old.NextPlan)
		if len(n.GoodSentences) > 0 {
			old.GoodSentences = slices.Clone(n.GoodSentences)
		}
		if n.LongestJPStretchMin > 0 {
			old.LongestJPStretchMin = n.LongestJPStretchMin
		}
		if n.EnglishSwitches >= 0 {
			old.EnglishSwitches = n.EnglishSwitches
		}
		t.data.notes[id] = old
	}
	return nil
}

func (t *tx) LastFinishedSession(ctx context.Context, userID, except uuid.UUID) (store.Session, store.SessionNotes, error) {
	if err := t.check(ctx); err != nil {
		return store.Session{}, store.SessionNotes{}, err
	}
	var best store.Session
	for _, s := range t.data.sessions {
		if s.UserID == userID && s.ID != except && s.Status != store.SessionOpen && t.meaningful(s) && (best.ID == uuid.Nil || s.EndedAt.After(best.EndedAt)) {
			best = s
		}
	}
	if best.ID == uuid.Nil {
		return store.Session{}, store.SessionNotes{}, store.ErrNotFound
	}
	n, ok := t.data.notes[best.ID]
	if !ok {
		n = store.SessionNotes{GoodSentences: []string{}, EnglishSwitches: -1}
	}
	n.GoodSentences = slices.Clone(n.GoodSentences)
	return best, n, nil
}

func (t *tx) DueCards(ctx context.Context, userID uuid.UUID, before time.Time, limit int) ([]store.WordCard, int, error) {
	if err := t.check(ctx); err != nil {
		return nil, 0, err
	}
	var due []store.WordCard
	for _, c := range t.data.cards {
		if c.UserID == userID && c.Due.Before(before) {
			due = append(due, store.WordCard{Word: t.data.words[c.WordID], Card: c})
		}
	}
	slices.SortFunc(due, func(a, b store.WordCard) int {
		return cmp.Or(a.Card.Due.Compare(b.Card.Due), strings.Compare(a.Card.ID.String(), b.Card.ID.String()))
	})
	return due[:min(len(due), max(limit, 0))], len(due), nil
}

func (t *tx) Stats(ctx context.Context, userID uuid.UUID, matureStability float64, since time.Time) (store.Stats, error) {
	if err := t.check(ctx); err != nil {
		return store.Stats{}, err
	}
	var s store.Stats
	for _, w := range t.data.words {
		if w.UserID == userID {
			s.Words++
		}
	}
	for _, c := range t.data.cards {
		if c.UserID == userID && c.State == 2 && c.Stability >= matureStability {
			s.MatureWords++
		}
	}
	for _, x := range t.data.sessions {
		if x.UserID != userID || x.Status == store.SessionOpen {
			continue
		}
		if t.meaningful(x) {
			s.Sessions++
		}
		if !x.StartedAt.Before(since) {
			s.MinutesSince += x.Minutes // every finished lesson, as in Postgres
		}
	}
	return s, nil
}

func (t *tx) MistakePattern(ctx context.Context, userID uuid.UUID, key string) (store.MistakePattern, error) {
	if err := t.check(ctx); err != nil {
		return store.MistakePattern{}, err
	}
	for _, p := range t.data.mistakes {
		if p.UserID == userID && p.Key == key {
			return p, nil
		}
	}
	return store.MistakePattern{}, store.ErrNotFound
}

func (t *tx) SaveMistakePattern(ctx context.Context, p store.MistakePattern) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if store.HasNUL(p.Key, p.Category, p.Description, p.ExampleWrong, p.ExampleRight) {
		return t.fail(store.ErrInvalidText)
	}
	if _, ok := t.data.users[p.UserID]; !ok {
		return t.fail(store.ErrNotFound)
	}
	for id, other := range t.data.mistakes {
		if id != p.ID && other.UserID == p.UserID && other.Key == p.Key {
			return t.fail(store.ErrDuplicate)
		}
	}
	p.FirstSeenAt, p.LastSeenAt = micro(p.FirstSeenAt), micro(p.LastSeenAt)
	if !p.LastCorrectAt.IsZero() {
		p.LastCorrectAt = micro(p.LastCorrectAt)
	}
	t.data.mistakes[p.ID] = p
	return nil
}

func (t *tx) SessionErrorWrongs(ctx context.Context, sessionID, patternID uuid.UUID) ([]string, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	var out []string
	for _, e := range t.data.events {
		if e.SessionID == sessionID && e.PatternID == patternID && e.Kind == "error" && e.Wrong != "" {
			out = append(out, e.Wrong)
		}
	}
	slices.Sort(out)
	return out, nil
}

func (t *tx) CreateMistakeEvent(ctx context.Context, e store.MistakeEvent) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if store.HasNUL(e.Wrong, e.Right) {
		return t.fail(store.ErrInvalidText)
	}
	if _, ok := t.data.mistakes[e.PatternID]; !ok {
		return t.fail(store.ErrNotFound)
	}
	e.CreatedAt = micro(e.CreatedAt)
	t.data.events[e.ID] = e
	return nil
}

func (t *tx) FocusMistakes(ctx context.Context, userID uuid.UUID, limit int) ([]store.MistakePattern, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	var out []store.MistakePattern
	for _, p := range t.data.mistakes {
		if p.UserID == userID && p.Status != "fixed" {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b store.MistakePattern) int {
		return cmp.Or(cmp.Compare(rankStatus(a.Status), rankStatus(b.Status)), b.LastSeenAt.Compare(a.LastSeenAt),
			cmp.Compare(b.Errors, a.Errors), strings.Compare(a.Key, b.Key))
	})
	return out[:min(len(out), max(limit, 0))], nil
}

func rankStatus(s string) int {
	if s == "active" {
		return 0
	}
	return 1
}

func (t *tx) PatternKeys(ctx context.Context, userID uuid.UUID, limit int) ([]string, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	var open []store.MistakePattern
	for _, p := range t.data.mistakes {
		if p.UserID == userID {
			open = append(open, p)
		}
	}
	fixed := func(p store.MistakePattern) int {
		if p.Status == "fixed" {
			return 1
		}
		return 0
	}
	slices.SortFunc(open, func(a, b store.MistakePattern) int {
		return cmp.Or(cmp.Compare(fixed(a), fixed(b)), b.LastSeenAt.Compare(a.LastSeenAt), strings.Compare(a.Key, b.Key))
	})
	out := []string{}
	for _, p := range open[:min(len(open), max(limit, 0))] {
		out = append(out, p.Key)
	}
	return out, nil
}

func (t *tx) SaveProfile(ctx context.Context, p store.Profile, _ time.Time) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if store.HasNUL(append(append([]string{p.Level, p.Goal, p.TeachingNotes, p.NativeLanguage}, p.Interests...), p.Quirks...)...) {
		return t.fail(store.ErrInvalidText)
	}
	if _, ok := t.data.profiles[p.UserID]; !ok {
		return t.fail(store.ErrNotFound)
	}
	p.Interests, p.Quirks = slices.Clone(p.Interests), slices.Clone(p.Quirks)
	p.OnboardedAt = micro(p.OnboardedAt)
	t.data.profiles[p.UserID] = p
	return nil
}

func (t *tx) UpdateUser(ctx context.Context, u store.User) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if store.HasNUL(u.DisplayName, u.Timezone) {
		return t.fail(store.ErrInvalidText)
	}
	old, ok := t.data.users[u.ID]
	if !ok {
		return t.fail(store.ErrNotFound)
	}
	old.DisplayName, old.Timezone = u.DisplayName, u.Timezone
	t.data.users[u.ID] = old
	return nil
}

func (t *tx) ActivePlan(ctx context.Context, userID uuid.UUID) (store.Plan, []store.Unit, error) {
	if err := t.check(ctx); err != nil {
		return store.Plan{}, nil, err
	}
	for _, p := range t.data.plans {
		if p.UserID != userID || p.Status != "active" {
			continue
		}
		var units []store.Unit
		for _, u := range t.data.units {
			if u.PlanID == p.ID {
				u.GrammarPoints = slices.Clone(u.GrammarPoints)
				units = append(units, u)
			}
		}
		slices.SortFunc(units, func(a, b store.Unit) int { return cmp.Compare(a.Week, b.Week) })
		return p, units, nil
	}
	return store.Plan{}, nil, store.ErrNotFound
}

func (t *tx) CreatePlan(ctx context.Context, p store.Plan, units []store.Unit) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if _, ok := t.data.users[p.UserID]; !ok {
		return t.fail(store.ErrNotFound)
	}
	for _, other := range t.data.plans {
		if other.UserID == p.UserID && other.Status == "active" {
			return t.fail(store.ErrDuplicate)
		}
	}
	for _, u := range units {
		if store.HasNUL(append([]string{u.Situation, u.CanDo, u.Checkpoint}, u.GrammarPoints...)...) {
			return t.fail(store.ErrInvalidText)
		}
	}
	if store.HasNUL(p.Title, p.Goal) {
		return t.fail(store.ErrInvalidText)
	}
	p.CreatedAt = micro(p.CreatedAt)
	t.data.plans[p.ID] = p
	for _, u := range units {
		u.GrammarPoints = slices.Clone(u.GrammarPoints)
		u.CompletedAt = micro(u.CompletedAt)
		t.data.units[u.ID] = u
	}
	return nil
}

func (t *tx) ArchivePlan(ctx context.Context, userID, planID uuid.UUID) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if p, ok := t.data.plans[planID]; ok && p.UserID == userID {
		p.Status = "archived"
		t.data.plans[planID] = p
	}
	return nil
}

func (t *tx) SetUnitStatus(ctx context.Context, unitID uuid.UUID, status string, completedAt time.Time) error {
	if err := t.check(ctx); err != nil {
		return err
	}
	if u, ok := t.data.units[unitID]; ok {
		u.Status, u.CompletedAt = status, micro(completedAt)
		t.data.units[unitID] = u
	}
	return nil
}

func (t *tx) UnitWords(ctx context.Context, unitID uuid.UUID) (int, error) {
	if err := t.check(ctx); err != nil {
		return 0, err
	}
	n := 0
	for _, u := range t.data.unitOf {
		if u == unitID {
			n++
		}
	}
	return n, nil
}

func (t *tx) SessionRows(ctx context.Context, userID uuid.UUID, from, to domain.Date) ([]store.SessionRow, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	var out []store.SessionRow
	for _, s := range t.data.sessions {
		if s.UserID != userID || s.Status == store.SessionOpen || s.LocalDate.Before(from) || to.Before(s.LocalDate) {
			continue
		}
		n, ok := t.data.notes[s.ID]
		if !ok {
			n = store.SessionNotes{GoodSentences: []string{}, EnglishSwitches: -1}
		}
		n.GoodSentences = slices.Clone(n.GoodSentences)
		out = append(out, store.SessionRow{Session: s, Notes: n})
	}
	slices.SortFunc(out, func(a, b store.SessionRow) int {
		return cmp.Or(a.Session.StartedAt.Compare(b.Session.StartedAt), strings.Compare(a.Session.ID.String(), b.Session.ID.String()))
	})
	return out, nil
}

func (t *tx) ReviewTally(ctx context.Context, userID uuid.UUID, since time.Time) (store.ReviewTally, error) {
	if err := t.check(ctx); err != nil {
		return store.ReviewTally{}, err
	}
	var r store.ReviewTally
	for _, l := range t.data.logs {
		if l.UserID != userID || l.ReviewedAt.Before(since) {
			continue
		}
		r.Count++
		if l.Answer != "" {
			r.Answered++
		}
		switch l.Result {
		case "recalled":
			r.Recalled++
		case "recalled_with_hint":
			r.Hinted++
		}
	}
	return r, nil
}

func (t *tx) AnsweredReviews(ctx context.Context, userID uuid.UUID, since time.Time, limit int) ([]store.AnsweredReview, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	var logs []store.ReviewLog
	for _, l := range t.data.logs {
		if l.UserID == userID && l.Answer != "" && !l.ReviewedAt.Before(since) {
			logs = append(logs, l)
		}
	}
	slices.SortFunc(logs, func(a, b store.ReviewLog) int {
		return cmp.Or(b.ReviewedAt.Compare(a.ReviewedAt), strings.Compare(a.ID.String(), b.ID.String()))
	})
	var out []store.AnsweredReview
	for _, l := range logs[:min(limit, len(logs))] {
		out = append(out, store.AnsweredReview{Word: t.data.words[t.data.cards[l.CardID].WordID].Surface, Answer: l.Answer, Result: l.Result, ReviewedAt: l.ReviewedAt, SessionID: l.SessionID})
	}
	return out, nil
}

func (t *tx) SessionActivity(ctx context.Context, sessionID uuid.UUID) (store.SessionActivity, error) {
	if err := t.check(ctx); err != nil {
		return store.SessionActivity{}, err
	}
	var a store.SessionActivity
	for _, l := range t.data.logs {
		if l.SessionID == sessionID {
			a.Reviews++
		}
	}
	for _, w := range t.data.words {
		if w.FirstSessionID == sessionID {
			a.Words++
		}
	}
	for _, e := range t.data.events {
		if e.SessionID == sessionID && e.Kind == "error" {
			a.Mistakes++
		}
	}
	return a, nil
}

func (t *tx) WordTally(ctx context.Context, userID uuid.UUID, since time.Time, matureStability float64) (store.WordTally, error) {
	if err := t.check(ctx); err != nil {
		return store.WordTally{}, err
	}
	var w store.WordTally
	for _, x := range t.data.words {
		if x.UserID == userID {
			w.Total++
			if !x.CreatedAt.Before(since) {
				w.AddedSince++
			}
		}
	}
	for _, c := range t.data.cards {
		if c.UserID != userID {
			continue
		}
		if c.State == 2 && c.Stability >= matureStability {
			w.Mature++
		}
		if c.State == 1 || c.State == 3 {
			w.Learning++
		}
	}
	return w, nil
}

func (t *tx) MistakeTally(ctx context.Context, userID uuid.UUID, since time.Time) (int, int, error) {
	if err := t.check(ctx); err != nil {
		return 0, 0, err
	}
	open, fixed := 0, 0
	for _, p := range t.data.mistakes {
		if p.UserID != userID {
			continue
		}
		if p.Status == "fixed" {
			if !p.LastSeenAt.Before(since) {
				fixed++
			}
		} else {
			open++
		}
	}
	return open, fixed, nil
}

func (t *tx) ListWords(ctx context.Context, userID uuid.UUID, f store.WordFilter, limit int) ([]store.WordCard, int, error) {
	if err := t.check(ctx); err != nil {
		return nil, 0, err
	}
	var hits []store.WordCard
	for _, c := range t.data.cards {
		w, ok := t.data.words[c.WordID]
		if c.UserID != userID || !ok {
			continue
		}
		match := true
		switch f.Kind {
		case "due":
			match = c.Due.Before(f.DueBefore) // the fake never suspends a card, so none is skipped
		case "learning":
			match = c.State == 1 || c.State == 3
		case "mature":
			match = c.State == 2 && c.Stability >= f.MatureStability
		case "lapsed":
			match = c.Lapses > 0
		}
		if match {
			hits = append(hits, store.WordCard{Word: w, Card: c})
		}
	}
	slices.SortFunc(hits, func(a, b store.WordCard) int {
		if f.Kind == "due" {
			return cmp.Or(a.Card.Due.Compare(b.Card.Due), strings.Compare(a.Card.ID.String(), b.Card.ID.String()))
		}
		return cmp.Or(b.Word.CreatedAt.Compare(a.Word.CreatedAt), strings.Compare(a.Word.ID.String(), b.Word.ID.String()))
	})
	return slices.Clone(hits[:min(len(hits), max(limit, 0))]), len(hits), nil
}

func (t *tx) ListMistakes(ctx context.Context, userID uuid.UUID, limit int) ([]store.MistakePattern, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	rank := map[string]int{"active": 0, "improving": 1, "fixed": 2}
	var out []store.MistakePattern
	for _, p := range t.data.mistakes {
		if p.UserID == userID {
			out = append(out, p)
		}
	}
	slices.SortFunc(out, func(a, b store.MistakePattern) int {
		return cmp.Or(cmp.Compare(rank[a.Status], rank[b.Status]), b.LastSeenAt.Compare(a.LastSeenAt), strings.Compare(a.Key, b.Key))
	})
	return out[:min(len(out), max(limit, 0))], nil
}
