//go:build integration

package postgres

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

// A suspended card is never due: the dashboard's "due" list must agree with DueCards and with
// the due counts. No Tx method suspends a card (nothing in the product does yet) and the
// memstore fake has no suspended flag, so this runs on Postgres only.
func TestListWordsDueSkipsSuspendedCards(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	u := storetest.NewUser("a")
	due := time.Date(2026, 12, 8, 0, 0, 0, 0, time.UTC)
	var ids [2]uuid.UUID
	err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		for i, key := range []string{"一", "二"} {
			w, _, err := tx.UpsertWord(ctx, storetest.NewWord(u.ID, key, key, uuid.Nil), due)
			if err != nil {
				return err
			}
			ids[i] = uuid.New()
			if err := tx.CreateCard(ctx, store.Card{ID: ids[i], UserID: u.ID, WordID: w.ID, Due: due}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.pool.Exec(ctx, `UPDATE cards SET suspended = true WHERE id = $1`, ids[1]); err != nil {
		t.Fatal(err)
	}
	err = db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		f := store.WordFilter{Kind: "due", DueBefore: due.Add(time.Hour)}
		got, n, err := tx.ListWords(ctx, u.ID, f, 10)
		if err != nil || n != 1 || len(got) != 1 || got[0].Card.ID != ids[0] {
			t.Errorf("due list: %d rows, total %d, %v", len(got), n, err)
		}
		_, total, err := tx.DueCards(ctx, u.ID, f.DueBefore, 0)
		if err != nil || total != 1 {
			t.Errorf("DueCards total %d, %v", total, err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

// Deleting a plan sets plan_unit_id to NULL on sessions and words, which scans the referencing
// column unless it is indexed.
func TestPlanUnitForeignKeysAreIndexed(t *testing.T) {
	db := open(t)
	for _, name := range []string{"words_plan_unit", "sessions_plan_unit"} {
		var n int
		err := db.pool.QueryRow(context.Background(), `SELECT count(*) FROM pg_indexes WHERE schemaname = current_schema() AND indexname = $1`, name).Scan(&n)
		if err != nil || n != 1 {
			t.Errorf("index %s: found %d, %v", name, n, err)
		}
	}
}
