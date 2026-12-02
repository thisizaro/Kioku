//go:build integration

package app

import (
	"context"
	"testing"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/postgres"
	"github.com/thisizaro/kioku/internal/store/postgres/pgtest"
)

func TestQA_BundleOnPostgres(t *testing.T) {
	defectBundleSuite(t, func(t *testing.T) store.DB {
		url := pgtest.URL(t)
		ctx := context.Background()
		if err := postgres.Migrate(ctx, url, "up"); err != nil {
			t.Fatal(err)
		}
		db, err := postgres.Open(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(db.Close)
		return db
	})
}
