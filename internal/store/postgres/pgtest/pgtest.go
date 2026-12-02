//go:build integration

// Package pgtest gives integration tests a private Postgres schema.
package pgtest

import (
	"context"
	"net/url"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Schema creates an empty schema in DATABASE_URL, dropped when the test ends. It fails the
// test if DATABASE_URL is not set, so integration tests never pass without a database.
func Schema(t *testing.T) (databaseURL, schema string) {
	t.Helper()
	databaseURL = os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		t.Fatal("DATABASE_URL is not set")
	}
	ctx := context.Background()
	conn, err := pgx.Connect(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	schema = "kioku_test_" + uuid.NewString()[:8]
	if _, err := conn.Exec(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := conn.Exec(ctx, "DROP SCHEMA "+schema+" CASCADE"); err != nil {
			t.Error(err)
		}
		_ = conn.Close(ctx)
	})
	return databaseURL, schema
}

// URL is like Schema, as one URL that selects the schema.
func URL(t *testing.T) string {
	t.Helper()
	base, schema := Schema(t)
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	return u.String()
}
