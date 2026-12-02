package memstore

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/store"
)

// Postgres's TouchToken is an UPDATE: an unknown id changes no row and returns nil. The fake
// returns store.ErrNotFound, so the two stores disagree (reproduced against Postgres in a
// kioku_test_ schema). Whichever answer is chosen belongs in storetest.
func TestQA_TouchUnknownTokenMatchesPostgres(t *testing.T) {
	err := New().InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		return tx.TouchToken(ctx, uuid.New(), time.Date(2026, 12, 8, 18, 30, 0, 0, time.UTC), time.Minute)
	})
	if err != nil {
		t.Errorf("memstore: %v; postgres: <nil>", err)
	}
}
