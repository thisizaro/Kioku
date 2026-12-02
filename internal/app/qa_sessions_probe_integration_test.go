//go:build integration

package app

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/postgres"
	"github.com/thisizaro/kioku/internal/store/postgres/pgtest"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

func TestProbeSessionsOnPostgres(t *testing.T) {
	probeSuite(t, openPostgres)
}

// 9.6 / 16.3: a 3-minute session with 0 reviews and 0 words does not count; 3 reviews do;
// 2 reviews do not; 1 new word does. PracticeDays SQL is otherwise untested.
func TestProbePracticeThresholdsOnPostgres(t *testing.T) {
	ctx := context.Background()
	url := pgtest.URL(t)
	if err := postgres.Migrate(ctx, url, "up"); err != nil {
		t.Fatal(err)
	}
	db, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close(ctx) })

	u := storetest.NewUser("a")
	day := func(n int) domain.Date { return domain.Date{Year: 2026, Month: time.December, Day: n} }
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	type c struct {
		day     domain.Date
		minutes int
		reviews int
		words   int
	}
	cases := []c{
		{day(1), 3, 0, 0}, // no
		{day(2), 3, 3, 0}, // yes: 3 reviews
		{day(3), 3, 2, 0}, // no: 2 reviews
		{day(4), 0, 0, 1}, // yes: 1 word
		{day(5), 4, 2, 0}, // no
	}
	var ids []uuid.UUID
	if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		for _, x := range cases {
			s := storetest.NewSession(u.ID, at, x.day)
			if err := tx.CreateSession(ctx, s); err != nil {
				return err
			}
			if err := tx.EndSession(ctx, s.ID, store.SessionClosed, at.Add(time.Duration(x.minutes)*time.Minute), x.minutes); err != nil {
				return err
			}
			ids = append(ids, s.ID)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	n := 0
	for i, x := range cases {
		for range max(x.reviews, x.words) {
			n++
			var wid, cid uuid.UUID
			first := any(nil)
			if x.words > 0 {
				first = ids[i]
			}
			key := "w" + string(rune('a'+n))
			if err := conn.QueryRow(ctx, `INSERT INTO words (user_id, surface, surface_norm, reading, reading_norm, meaning, first_session_id)
				VALUES ($1, $2, $2, 'x', 'x', 'm', $3) RETURNING id`, u.ID, key, first).Scan(&wid); err != nil {
				t.Fatal(err)
			}
			if err := conn.QueryRow(ctx, `INSERT INTO cards (user_id, word_id, due) VALUES ($1, $2, $3) RETURNING id`, u.ID, wid, at).Scan(&cid); err != nil {
				t.Fatal(err)
			}
			if x.reviews > 0 {
				if _, err := conn.Exec(ctx, `INSERT INTO review_logs (user_id, card_id, session_id, result, mode, rating, state, due, stability, difficulty, scheduled_days, remaining_steps)
					VALUES ($1, $2, $3, 'recalled', 'production', 3, 0, $4, 0, 0, 0, 0)`, u.ID, cid, ids[i], at); err != nil {
					t.Fatal(err)
				}
			}
		}
	}
	var got []domain.Date
	if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		got, err = tx.PracticeDays(ctx, u.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	want := []domain.Date{day(2), day(4)}
	if len(got) != len(want) || got[0] != want[0] || got[1] != want[1] {
		t.Errorf("practice days %v, want %v", got, want)
	}
}
