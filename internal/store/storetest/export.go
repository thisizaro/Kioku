package storetest

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/store"
)

// ExportContract checks the Exporter side of an implementation's transactions. open returns
// a migrated, empty store.
func ExportContract(t *testing.T, open func(t *testing.T) store.DB) {
	for name, f := range map[string]func(*testing.T, store.DB){
		"users":                 exportUsers,
		"everything of a user":  exportEverything,
		"nothing of a new user": exportEmpty,
	} {
		t.Run(name, func(t *testing.T) { f(t, open(t)) })
	}
}

func exporter(t *testing.T, db store.DB, f func(context.Context, store.Exporter) error) {
	t.Helper()
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		e, err := store.AsExporter(tx)
		if err != nil {
			return err
		}
		return f(ctx, e)
	})
}

func exportUsers(t *testing.T, db store.DB) {
	older, newer := NewUser("older"), NewUser("newer")
	older.CreatedAt, newer.CreatedAt = at.Add(-time.Hour), at
	inTx(t, db, create(newer))
	inTx(t, db, create(older))
	exporter(t, db, func(ctx context.Context, e store.Exporter) error {
		all, err := e.AllUsers(ctx)
		if err != nil || len(all) != 2 || all[0] != older || all[1] != newer {
			t.Errorf("all users %+v %v", all, err)
		}
		got, err := e.ExportUser(ctx, newer.ID)
		if err != nil || got != newer {
			t.Errorf("user %+v %v", got, err)
		}
		if _, err := e.ExportUser(ctx, uuid.New()); !errors.Is(err, store.ErrNotFound) {
			t.Errorf("unknown user: %v", err)
		}
		return nil
	})
}

func exportEmpty(t *testing.T, db store.DB) {
	u := withUser(t, db)
	exporter(t, db, func(ctx context.Context, e store.Exporter) error {
		s, err1 := e.ExportSessions(ctx, u.ID)
		w, err2 := e.ExportWords(ctx, u.ID)
		c, err3 := e.ExportCards(ctx, u.ID)
		l, err4 := e.ExportReviewLogs(ctx, u.ID)
		m, err5 := e.ExportMistakePatterns(ctx, u.ID)
		ev, err6 := e.ExportMistakeEvents(ctx, u.ID)
		p, err7 := e.ExportPlans(ctx, u.ID)
		if err := errors.Join(err1, err2, err3, err4, err5, err6, err7); err != nil {
			return err
		}
		if len(s)+len(w)+len(c)+len(l)+len(m)+len(ev)+len(p) != 0 {
			t.Errorf("a new user has data: %v %v %v %v %v %v %v", s, w, c, l, m, ev, p)
		}
		return nil
	})
}

// seedLearner gives u (and, to prove scoping, other) one of everything: two sessions, two
// words with cards, a review, two patterns with events and two plans.
func seedLearner(t *testing.T, db store.DB, u store.User) (plans [2]store.Plan, units []store.Unit) {
	t.Helper()
	archived, oldUnits := newPlan(u.ID, 1)
	archived.CreatedAt = at.Add(-48 * time.Hour)
	active, units := newPlan(u.ID, 2)
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreatePlan(ctx, archived, oldUnits); err != nil {
			return err
		}
		if err := tx.ArchivePlan(ctx, u.ID, archived.ID); err != nil {
			return err
		}
		return tx.CreatePlan(ctx, active, units)
	})
	archived.Status = "archived"
	closed := NewSession(u.ID, at, day)
	open := NewSession(u.ID, at.Add(time.Hour), day)
	inTx(t, db, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateSession(ctx, open); err != nil {
			return err
		}
		if err := tx.CreateSession(ctx, closed); err != nil {
			return err
		}
		if err := tx.SetSessionNotes(ctx, closed.ID, store.SessionNotes{Summary: "s", NextPlan: "n",
			GoodSentences: []string{"よし"}, LongestJPStretchMin: 2.5, EnglishSwitches: 3}); err != nil {
			return err
		}
		if err := tx.EndSession(ctx, closed.ID, store.SessionClosed, at.Add(20*time.Minute), 20); err != nil {
			return err
		}
		for i, key := range []string{"二", "一"} {
			w := NewWord(u.ID, key, "m", closed.ID)
			w.CreatedAt, w.UpdatedAt, w.Tags = at.Add(time.Duration(i)*time.Minute), at.Add(time.Duration(i)*time.Minute), []string{"t"}
			w.PlanUnitID = units[0].ID
			if _, _, err := tx.UpsertWord(ctx, w, at); err != nil {
				return err
			}
			card := store.Card{ID: uuid.New(), UserID: u.ID, WordID: w.ID, Due: at.Add(24 * time.Hour), Stability: 1.5, State: 2, LastReview: at}
			if err := tx.CreateCard(ctx, card); err != nil {
				return err
			}
			if i == 0 {
				if err := tx.CreateReviewLog(ctx, store.ReviewLog{ID: uuid.New(), UserID: u.ID, CardID: card.ID, SessionID: closed.ID,
					Result: "recalled", Mode: "production", Rating: 3, Note: "ok", Answer: "答え", ReviewedAt: at, State: 2, Due: card.Due,
					Stability: 1.5, ScheduledDays: 1}); err != nil {
					return err
				}
			}
		}
		for i, key := range []string{"particle-ni-vs-de", "fixed-one"} {
			p := store.MistakePattern{ID: uuid.New(), UserID: u.ID, Key: key, Category: "particle", Description: "d",
				ExampleWrong: "w", ExampleRight: "r", Errors: 2, Status: []string{"active", "fixed"}[i],
				FirstSeenAt: at.Add(time.Duration(i) * time.Hour), LastSeenAt: at.Add(time.Duration(i) * time.Hour)}
			if err := tx.SaveMistakePattern(ctx, p); err != nil {
				return err
			}
			if err := tx.CreateMistakeEvent(ctx, store.MistakeEvent{ID: uuid.New(), PatternID: p.ID, SessionID: closed.ID,
				Kind: "error", Wrong: "学校に", Right: "学校で", CreatedAt: at.Add(time.Duration(i) * time.Minute)}); err != nil {
				return err
			}
		}
		return nil
	})
	return [2]store.Plan{archived, active}, units
}

func exportEverything(t *testing.T, db store.DB) {
	u, other := withUser(t, db), withUser(t, db)
	plans, units := seedLearner(t, db, u)
	seedLearner(t, db, other)
	exporter(t, db, func(ctx context.Context, e store.Exporter) error {
		sessions, err := e.ExportSessions(ctx, u.ID)
		if err != nil {
			return err
		}
		if len(sessions) != 2 || sessions[0].Session.Status != store.SessionClosed || sessions[1].Session.Status != store.SessionOpen {
			t.Fatalf("sessions %+v", sessions)
		}
		n := sessions[0].Notes
		if n.Summary != "s" || n.NextPlan != "n" || !slices.Equal(n.GoodSentences, []string{"よし"}) || n.LongestJPStretchMin != 2.5 ||
			n.EnglishSwitches != 3 || sessions[0].Session.Minutes != 20 || !sessions[0].Session.EndedAt.Equal(at.Add(20*time.Minute)) {
			t.Errorf("closed session %+v", sessions[0])
		}
		if o := sessions[1].Notes; o.Summary != "" || len(o.GoodSentences) != 0 || o.EnglishSwitches != -1 || !sessions[1].Session.EndedAt.IsZero() {
			t.Errorf("open session %+v", sessions[1])
		}

		words, err := e.ExportWords(ctx, u.ID)
		if err != nil {
			return err
		}
		if len(words) != 2 || words[0].Surface != "二" || words[1].Surface != "一" || words[0].PlanUnitID != units[0].ID ||
			words[0].FirstSessionID != sessions[0].Session.ID || !slices.Equal(words[0].Tags, []string{"t"}) || words[0].UserID != u.ID {
			t.Errorf("words %+v", words)
		}

		cards, err := e.ExportCards(ctx, u.ID)
		if err != nil {
			return err
		}
		if len(cards) != 2 || cards[0].Card.ID.String() > cards[1].Card.ID.String() || cards[0].Suspended || cards[0].Card.UserID != u.ID ||
			cards[0].Card.Stability != 1.5 || !cards[0].Card.LastReview.Equal(at) {
			t.Errorf("cards %+v", cards)
		}

		logs, err := e.ExportReviewLogs(ctx, u.ID)
		if err != nil {
			return err
		}
		if len(logs) != 1 || logs[0].Note != "ok" || logs[0].Answer != "答え" || logs[0].SessionID != sessions[0].Session.ID || logs[0].UserID != u.ID || logs[0].Rating != 3 {
			t.Errorf("review logs %+v", logs)
		}

		patterns, err := e.ExportMistakePatterns(ctx, u.ID)
		if err != nil {
			return err
		}
		if len(patterns) != 2 || patterns[0].Key != "particle-ni-vs-de" || patterns[1].Status != "fixed" || patterns[0].UserID != u.ID {
			t.Errorf("patterns %+v", patterns)
		}

		events, err := e.ExportMistakeEvents(ctx, u.ID)
		if err != nil {
			return err
		}
		if len(events) != 2 || events[0].PatternID != patterns[0].ID || events[1].PatternID != patterns[1].ID ||
			events[0].Wrong != "学校に" || events[0].Right != "学校で" || events[0].SessionID != sessions[0].Session.ID {
			t.Errorf("events %+v", events)
		}

		got, err := e.ExportPlans(ctx, u.ID)
		if err != nil {
			return err
		}
		if len(got) != 2 || got[0].Plan != plans[0] || got[1].Plan != plans[1] || len(got[0].Units) != 1 || len(got[1].Units) != 2 ||
			got[1].Units[1].Week != 2 || !slices.Equal(got[1].Units[0].GrammarPoints, []string{"は", "です"}) || got[1].Units[0].ID != units[0].ID {
			t.Errorf("plans %+v", got)
		}
		return nil
	})
}
