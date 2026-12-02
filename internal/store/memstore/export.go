package memstore

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/store"
)

// sortRows sorts rows by key, then id.
func sortRows[T any](rows []T, key func(T) (time.Time, uuid.UUID)) {
	slices.SortFunc(rows, func(a, b T) int {
		ta, ia := key(a)
		tb, ib := key(b)
		return cmp.Or(ta.Compare(tb), strings.Compare(ia.String(), ib.String()))
	})
}

// Both transaction types export (AsExporter relies on it at run time).
var _ store.Exporter = (*tx)(nil)

func (t *tx) AllUsers(ctx context.Context) ([]store.User, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	out := slices.Collect(maps.Values(t.data.users))
	sortRows(out, func(u store.User) (time.Time, uuid.UUID) { return u.CreatedAt, u.ID })
	return out, nil
}

func (t *tx) ExportUser(ctx context.Context, id uuid.UUID) (store.User, error) {
	if err := t.check(ctx); err != nil {
		return store.User{}, err
	}
	u, ok := t.data.users[id]
	if !ok {
		return store.User{}, store.ErrNotFound
	}
	return u, nil
}

func (t *tx) ExportSessions(ctx context.Context, userID uuid.UUID) ([]store.SessionRow, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	var out []store.SessionRow
	for _, s := range t.data.sessions {
		if s.UserID != userID {
			continue
		}
		n, ok := t.data.notes[s.ID]
		if !ok {
			n = store.SessionNotes{GoodSentences: []string{}, EnglishSwitches: -1}
		}
		n.GoodSentences = slices.Clone(n.GoodSentences)
		out = append(out, store.SessionRow{Session: s, Notes: n})
	}
	sortRows(out, func(r store.SessionRow) (time.Time, uuid.UUID) { return r.Session.StartedAt, r.Session.ID })
	return out, nil
}

func (t *tx) ExportWords(ctx context.Context, userID uuid.UUID) ([]store.Word, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	var out []store.Word
	for _, w := range t.data.words {
		if w.UserID != userID {
			continue
		}
		w.Tags = slices.Clone(w.Tags)
		w.PlanUnitID = t.data.unitOf[w.ID]
		out = append(out, w)
	}
	sortRows(out, func(w store.Word) (time.Time, uuid.UUID) { return w.CreatedAt, w.ID })
	return out, nil
}

func (t *tx) ExportCards(ctx context.Context, userID uuid.UUID) ([]store.ExportCard, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	var out []store.ExportCard
	for _, c := range t.data.cards {
		if c.UserID == userID {
			out = append(out, store.ExportCard{Card: c}) // the fake never suspends a card
		}
	}
	slices.SortFunc(out, func(a, b store.ExportCard) int { return strings.Compare(a.Card.ID.String(), b.Card.ID.String()) })
	return out, nil
}

func (t *tx) ExportReviewLogs(ctx context.Context, userID uuid.UUID) ([]store.ReviewLog, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	var out []store.ReviewLog
	for _, l := range t.data.logs {
		if l.UserID == userID {
			out = append(out, l)
		}
	}
	sortRows(out, func(l store.ReviewLog) (time.Time, uuid.UUID) { return l.ReviewedAt, l.ID })
	return out, nil
}

func (t *tx) ExportMistakePatterns(ctx context.Context, userID uuid.UUID) ([]store.MistakePattern, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	var out []store.MistakePattern
	for _, p := range t.data.mistakes {
		if p.UserID == userID {
			out = append(out, p)
		}
	}
	sortRows(out, func(p store.MistakePattern) (time.Time, uuid.UUID) { return p.FirstSeenAt, p.ID })
	return out, nil
}

func (t *tx) ExportMistakeEvents(ctx context.Context, userID uuid.UUID) ([]store.MistakeEvent, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	var out []store.MistakeEvent
	for _, e := range t.data.events {
		if p, ok := t.data.mistakes[e.PatternID]; ok && p.UserID == userID {
			out = append(out, e)
		}
	}
	sortRows(out, func(e store.MistakeEvent) (time.Time, uuid.UUID) { return e.CreatedAt, e.ID })
	return out, nil
}

func (t *tx) ExportPlans(ctx context.Context, userID uuid.UUID) ([]store.ExportPlan, error) {
	if err := t.check(ctx); err != nil {
		return nil, err
	}
	var out []store.ExportPlan
	for _, p := range t.data.plans {
		if p.UserID != userID {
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
		out = append(out, store.ExportPlan{Plan: p, Units: units})
	}
	sortRows(out, func(p store.ExportPlan) (time.Time, uuid.UUID) { return p.Plan.CreatedAt, p.Plan.ID })
	return out, nil
}
