//go:build integration

package app

import (
	"context"
	"testing"

	"github.com/jackc/pgx/v5"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/postgres"
	"github.com/thisizaro/kioku/internal/store/postgres/pgtest"
)

func TestProbeBundleOnPostgres(t *testing.T) {
	urls := map[store.DB]string{}
	setDeadlinePG = func(t *testing.T, db store.DB, u store.User, d string) {
		t.Helper()
		ctx := context.Background()
		conn, err := pgx.Connect(ctx, urls[db])
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = conn.Close(ctx) }()
		if _, err := conn.Exec(ctx, `UPDATE learner_profiles SET goal_deadline = $2::date WHERE user_id = $1`, u.ID, d); err != nil {
			t.Fatal(err)
		}
	}
	bundleProbeSuite(t, func(t *testing.T) store.DB {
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
		urls[db] = url
		return db
	})
}
