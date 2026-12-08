//go:build integration

package postgres

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/postgres/pgtest"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

func open(t *testing.T) *DB {
	t.Helper()
	url, schema := pgtest.Schema(t)
	ctx := context.Background()
	if err := Migrate(ctx, url, "up", WithSchema(schema)); err != nil {
		t.Fatal(err)
	}
	db, err := Open(ctx, url, WithSchema(schema))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	return db
}

func TestContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) store.DB { return open(t) })
}

func tables(t *testing.T, url, schema string) int {
	t.Helper()
	conn, err := pgx.Connect(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var n int
	err = conn.QueryRow(context.Background(),
		`SELECT count(*) FROM information_schema.tables WHERE table_schema = $1 AND table_name <> 'goose_db_version'`, schema).Scan(&n)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestMigrateUpDownUp(t *testing.T) {
	url, schema := pgtest.Schema(t)
	for _, step := range []struct {
		cmd  string
		want int
	}{{"up", 11}, {"up", 11}, {"down", 11}, {"down", 11}, {"down", 9}, {"down", 7}, {"down", 7}, {"down", 0}, {"up", 11}} {
		if err := Migrate(context.Background(), url, step.cmd, WithSchema(schema)); err != nil {
			t.Fatalf("%s: %v", step.cmd, err)
		}
		if got := tables(t, url, schema); got != step.want {
			t.Errorf("after %s: %d tables, want %d", step.cmd, got, step.want)
		}
	}
	if err := Migrate(context.Background(), url, "sideways", WithSchema(schema)); err == nil {
		t.Error("unknown command accepted")
	}
}

func TestPoolSuitsPgBouncer(t *testing.T) {
	db := open(t)
	c := db.pool.Config()
	if c.MaxConns != 5 || c.ConnConfig.DefaultQueryExecMode != pgx.QueryExecModeExec {
		t.Errorf("MaxConns %d, mode %v", c.MaxConns, c.ConnConfig.DefaultQueryExecMode)
	}
}

// The exec mode sends parameters as text, where several Go types change meaning silently.
func TestExecModeParameters(t *testing.T) {
	db := open(t)
	ctx := context.Background()
	id := uuid.New()
	at := time.Date(2026, 12, 9, 0, 10, 0, 123456000, time.FixedZone("IST", 19800))
	var gotID uuid.UUID
	var gotJSON, gotDate string
	var gotAt time.Time
	err := db.pool.QueryRow(ctx, `SELECT $1::uuid, $2::jsonb->>0, $3::date::text, $4::timestamptz`,
		id, `["ナルト"]`, "2026-12-09", at).Scan(&gotID, &gotJSON, &gotDate, &gotAt)
	if err != nil {
		t.Fatal(err)
	}
	if gotID != id || gotJSON != "ナルト" || gotDate != "2026-12-09" || !gotAt.Equal(at) {
		t.Errorf("%v %q %q %v", gotID, gotJSON, gotDate, gotAt)
	}
}

func TestPing(t *testing.T) {
	db := open(t)
	if err := db.Ping(context.Background()); err != nil {
		t.Error(err)
	}
	db.Close()
	if err := db.Ping(context.Background()); err == nil {
		t.Error("a closed pool answered")
	}
}

func TestOpenRejectsBadURLWithoutLeakingIt(t *testing.T) {
	_, err := Open(context.Background(), "postgres://u:hunter2@[bad")
	if err == nil {
		t.Fatal("accepted")
	}
	if s := err.Error(); strings.Contains(s, "hunter2") {
		t.Errorf("err = %q", s)
	}
}

func TestConcurrentMigrationsAllSucceed(t *testing.T) {
	url, schema := pgtest.Schema(t)
	ctx := context.Background()
	for _, c := range []string{"up", "down"} {
		if err := Migrate(ctx, url, c, WithSchema(schema)); err != nil {
			t.Fatal(err)
		}
	}
	errs := make(chan error)
	for range 4 {
		go func() { errs <- Migrate(ctx, url, "up", WithSchema(schema)) }()
	}
	for range 4 {
		if err := <-errs; err != nil {
			t.Error(err)
		}
	}
}

func TestStatusDoesNotWrite(t *testing.T) {
	url, schema := pgtest.Schema(t)
	current, target, err := Version(context.Background(), url, WithSchema(schema))
	if err != nil || current != 0 || target != 6 {
		t.Errorf("%d %d %v", current, target, err)
	}
	conn, err := pgx.Connect(context.Background(), url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(context.Background()) }()
	var exists bool
	if err := conn.QueryRow(context.Background(), `SELECT to_regclass($1) IS NOT NULL`, schema+".goose_db_version").Scan(&exists); err != nil || exists {
		t.Errorf("status created the version table (err %v)", err)
	}
}

func TestDownWithNothingToUndo(t *testing.T) {
	url, schema := pgtest.Schema(t)
	if err := Migrate(context.Background(), url, "down", WithSchema(schema)); err != nil {
		t.Error(err)
	}
}

func TestConnectionErrorsHideTheURL(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	for _, url := range []string{
		"postgres://u:p@hunter2.invalid/secondhalf@127.0.0.1:1/db?sslmode=disable",
		"postgres://someuser:hunter2@127.0.0.1:1/somedb?sslmode=disable",
	} {
		db, err := Open(ctx, url)
		if err != nil {
			t.Fatal(err)
		}
		_, _, versionErr := Version(ctx, url)
		for name, err := range map[string]error{
			"migrate": Migrate(ctx, url, "up"), "version": versionErr, "ping": db.Ping(ctx),
			"tx": db.InTx(ctx, func(context.Context, store.Tx) error { return nil }),
		} {
			if err == nil || !strings.Contains(err.Error(), "cannot connect to the database") {
				t.Errorf("%s: %v", name, err)
				continue
			}
			for _, secret := range []string{"hunter2", "secondhalf", "someuser", "somedb", "127.0.0.1"} {
				if strings.Contains(err.Error(), secret) {
					t.Errorf("%s leaks %s: %v", name, secret, err)
				}
			}
		}
		db.Close()
	}
}

func TestBoundsCannotBeOverriddenByTheURL(t *testing.T) {
	db, err := Open(context.Background(), os.Getenv("DATABASE_URL")+"&pool_min_conns=20&pool_max_conns=50&connect_timeout=900")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	c := db.pool.Config()
	if c.MaxConns != 5 || c.MinConns != 0 || c.ConnConfig.ConnectTimeout != 5*time.Second || c.PingTimeout != 2*time.Second {
		t.Errorf("%d %d %v %v", c.MaxConns, c.MinConns, c.ConnConfig.ConnectTimeout, c.PingTimeout)
	}
	m, err := migrationConfig(os.Getenv("DATABASE_URL"))
	if err != nil || m.DefaultQueryExecMode != pgx.QueryExecModeExec || m.ConnectTimeout != 5*time.Second || m.RuntimeParams["lock_timeout"] == "" {
		t.Errorf("%+v %v", m, err)
	}
}
