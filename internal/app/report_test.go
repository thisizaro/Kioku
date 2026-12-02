package app

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

func reportSuite(t *testing.T, open func(*testing.T) store.DB) {
	for name, f := range map[string]func(*testing.T, store.DB){
		"tally":    reportTally,
		"one day":  reportOneDay,
		"no users": reportNoUsers,
	} {
		t.Run(name, func(t *testing.T) { f(t, open(t)) })
	}
}

func TestWeeklyReport(t *testing.T) {
	reportSuite(t, func(*testing.T) store.DB { return memstore.New() })
}

// autoClosed adds a lesson that the server closed after the learner went quiet.
func autoClosed(t *testing.T, db store.DB, u store.User, start string, minutes int) {
	t.Helper()
	at := ist(start)
	loc, _ := domain.Location(u.Timezone)
	s := store.Session{ID: uuid.New(), UserID: u.ID, Status: store.SessionOpen, Mode: "text", StartedAt: at, LastActivityAt: at,
		LocalDate: domain.LocalDate(at, loc)}
	err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateSession(ctx, s); err != nil {
			return err
		}
		return tx.EndSession(ctx, s.ID, store.SessionAutoClosed, at.Add(time.Duration(minutes)*time.Minute), minutes)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func reportTally(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	autoClosed(t, db, u, "2026-12-06T10:00:00", 5)
	autoClosed(t, db, u, "2026-11-20T10:00:00", 30) // before the window
	got, err := WeeklyReport(context.Background(), db, clk.Now(), 7)
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	r := got[0]
	if r.User.ID != u.ID || r.From.String() != "2026-12-03" || r.To.String() != "2026-12-09" {
		t.Errorf("who and range: %+v", r)
	}
	if r.Finished != 3 || r.Saved != 2 || r.AutoClosed != 1 || r.Minutes != 20+25+5 {
		t.Errorf("lessons: %+v", r)
	}
	if r.WordsAdded != 4 || r.Reviews != 2 || r.OpenMistakes != 0 {
		t.Errorf("words, reviews, mistakes: %+v", r)
	}
	// The report covers the same days as get_progress for the same length.
	p, err := l.Progress(context.Background(), u.ID, 7)
	if err != nil || p.From != r.From || p.To != r.To || p.Sessions != r.Finished || p.Minutes != r.Minutes ||
		p.Words.AddedSince != r.WordsAdded || p.Reviews != r.Reviews {
		t.Errorf("progress %+v disagrees with the report %+v (%v)", p, r, err)
	}
}

func reportOneDay(t *testing.T, db store.DB) {
	_, clk, _ := seededLearner(t, db)
	got, err := WeeklyReport(context.Background(), db, clk.Now(), 1)
	if err != nil || len(got) != 1 || got[0].From != got[0].To || got[0].Finished != 0 || got[0].WordsAdded != 0 {
		t.Errorf("%+v %v", got, err)
	}
}

func reportNoUsers(t *testing.T, db store.DB) {
	got, err := WeeklyReport(context.Background(), db, time.Now(), 7)
	if err != nil || len(got) != 0 {
		t.Errorf("%+v %v", got, err)
	}
}
