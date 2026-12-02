package app

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/srs"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

func (f faultyTx) DueCards(ctx context.Context, id uuid.UUID, before time.Time, limit int) ([]store.WordCard, int, error) {
	if f.fail == "DueCards" {
		return nil, 0, errInjected
	}
	return f.Tx.DueCards(ctx, id, before, limit)
}

func endProbeSuite(t *testing.T, open func(*testing.T) store.DB) {
	for name, f := range map[string]func(*testing.T, store.DB){
		"late failures roll back":   probeLateFailuresRollBack,
		"lesson across midnight":    probeAcrossMidnight,
		"foreign session id":        probeForeignSession,
		"auto_closed to closed":     probeAutoClosedToClosed,
		"reviews from a failed end": probeReviewsRolledBack,
	} {
		t.Run(name, func(t *testing.T) { f(t, open(t)) })
	}
}

func TestProbe_End(t *testing.T) {
	endProbeSuite(t, func(*testing.T) store.DB { return memstore.New() })
}

// A failure after the session is closed (streak, due count) or at the mode change still
// leaves nothing: the session stays open and no word or note is kept.
func probeLateFailuresRollBack(t *testing.T, db store.DB) {
	ctx := context.Background()
	for _, step := range []string{"SetSessionMode", "PracticeDays", "DueCards"} {
		l, clk, u := seededLearner(t, db)
		b, err := l.Start(ctx, u.ID, "text", nil)
		if err != nil {
			t.Fatal(err)
		}
		clk.add(10 * time.Minute)
		in := lessonInput(b.SessionID.String())
		in.Mode = "voice"
		bad := NewLessons(&faultyDB{DB: l.DB, fail: step}, clk, srs.NewScheduler())
		if _, err := bad.End(ctx, u.ID, in); !errors.Is(err, errInjected) {
			t.Fatalf("%s: %v", step, err)
		}
		_ = db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			s, err := tx.Session(ctx, u.ID, b.SessionID)
			if err != nil || s.Status != store.SessionOpen || s.Mode != "text" {
				t.Errorf("%s: session %+v %v", step, s, err)
			}
			if _, err := tx.WordCard(ctx, u.ID, "理由"); !errors.Is(err, store.ErrNotFound) {
				t.Errorf("%s: word kept: %v", step, err)
			}
			return nil
		})
	}
}

// A failed end leaves each reviewed card exactly as it was.
func probeReviewsRolledBack(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, db)
	card := func() store.Card {
		var c store.Card
		_ = db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			wc, err := tx.WordCard(ctx, u.ID, "便利")
			c = wc.Card
			return err
		})
		return c
	}
	before := card()
	clk.add(10 * time.Minute)
	bad := NewLessons(&faultyDB{DB: l.DB, fail: "SetSessionNotes"}, clk, srs.NewScheduler())
	if _, err := bad.End(ctx, u.ID, lessonInput("")); !errors.Is(err, errInjected) {
		t.Fatal(err)
	}
	if after := card(); after.Reps != before.Reps || !after.Due.Equal(before.Due) || after.Lapses != before.Lapses {
		t.Errorf("card changed: %+v to %+v", before, after)
	}
	// And the real end afterwards still grades it.
	got, err := l.End(ctx, u.ID, lessonInput(""))
	if err != nil || got.Saved.Reviews != 2 {
		t.Errorf("%+v %v", got, err)
	}
}

// 23:50 to 00:10 IST: the lesson keeps the day it started; due_tomorrow counts from the new day.
func probeAcrossMidnight(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, db)
	clk.set("2026-12-09T23:50:00")
	b, err := l.Start(ctx, u.ID, "text", nil)
	if err != nil {
		t.Fatal(err)
	}
	clk.set("2026-12-10T00:10:00")
	got, err := l.End(ctx, u.ID, EndInput{SessionID: b.SessionID.String(), Summary: "Late.",
		NewWords: []WordInput{{Word: "夜", Reading: "よる", Meaning: "night"}}})
	if err != nil {
		t.Fatal(err)
	}
	if got.LocalDate.String() != "2026-12-09" || got.Minutes != 20 || got.Streak.Current != 3 {
		t.Errorf("%+v", got)
	}
	// DEC-0036 open question: the lesson counts for 12-09, so at 00:10 on 12-10 today is not yet practised.
	if got.Streak.PracticedToday || got.DueTomorrow < 1 {
		t.Errorf("streak is computed for the lesson's day, not today: %+v", got)
	}
	found, err := l.Words.Search(ctx, u.ID, "夜", 1)
	if err != nil || len(found.Results) != 1 || found.Results[0].NextReview.String() != "2026-12-11" {
		t.Errorf("a word taught after midnight is due the next local day: %+v %v", found, err)
	}
}

// Another learner's lesson id: not found, and nothing of the call is saved anywhere.
func probeForeignSession(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, db)
	b, err := l.Start(ctx, u.ID, "text", nil)
	if err != nil {
		t.Fatal(err)
	}
	other := storetest.NewUser("Friend")
	if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, other); err != nil {
			return err
		}
		return tx.CreateProfile(ctx, other.ID)
	}); err != nil {
		t.Fatal(err)
	}
	clk.add(time.Minute)
	_, err = l.End(ctx, other.ID, EndInput{SessionID: b.SessionID.String(), Summary: "hijack",
		NewWords: []WordInput{{Word: "秘密", Reading: "ひみつ", Meaning: "secret"}}})
	if !errors.Is(err, errNoSession) {
		t.Errorf("foreign id: %v", err)
	}
	for _, id := range []uuid.UUID{u.ID, other.ID} {
		if r, err := l.Words.Search(ctx, id, "秘密", 8); err != nil || len(r.Results) != 0 {
			t.Errorf("saved for %v: %+v %v", id, r, err)
		}
	}
	_ = db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if s, err := tx.Session(ctx, u.ID, b.SessionID); err != nil || s.Status != store.SessionOpen {
			t.Errorf("owner's lesson changed: %+v %v", s, err)
		}
		return nil
	})
}

// An abandoned lesson ended later with its id: notes saved, minutes from its last activity
// kept, status closed; with minutes given, those win.
func probeAutoClosedToClosed(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, db)
	clk.set("2026-12-09T19:00:00")
	b, err := l.Start(ctx, u.ID, "text", nil)
	if err != nil {
		t.Fatal(err)
	}
	clk.add(25 * time.Minute)
	if _, err := l.Words.Add(ctx, u.ID, b.SessionID.String(), []WordInput{{Word: "窓", Reading: "まど", Meaning: "window"}}); err != nil {
		t.Fatal(err)
	}
	clk.add(4 * time.Hour)
	got, err := l.End(ctx, u.ID, EndInput{SessionID: b.SessionID.String(), Summary: "Came back."})
	if err != nil || got.SessionID != b.SessionID || got.Minutes != 25 || got.LocalDate.String() != "2026-12-09" {
		t.Errorf("%+v %v", got, err)
	}
	given := 30
	got, err = l.End(ctx, u.ID, EndInput{SessionID: b.SessionID.String(), Summary: "Came back.", Minutes: &given})
	if err != nil || got.Minutes != 30 {
		t.Errorf("%+v %v", got, err)
	}
	_ = db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		s, err := tx.Session(ctx, u.ID, b.SessionID)
		if err != nil || s.Status != store.SessionClosed || !s.EndedAt.Equal(ist("2026-12-09T19:25:00")) {
			t.Errorf("%+v %v", s, err)
		}
		return nil
	})
}
