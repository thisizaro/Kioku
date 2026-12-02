package postgres

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	"github.com/thisizaro/kioku/migrations"
)

const (
	migrateDeadline = 2 * time.Minute
	// A migration waiting for a table lock blocks every query behind it, so it gives up soon.
	migrateLockTimeout = "10s"
)

func migrationConfig(url string, opts ...Option) (*pgx.ConnConfig, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, errBadURL
	}
	bound(cfg, opts)
	cfg.RuntimeParams["lock_timeout"] = migrateLockTimeout // a direct connection, so no pooler objects
	return cfg, nil
}

// withProvider runs f with goose connected to the database.
func withProvider(ctx context.Context, url string, opts []Option, f func(context.Context, *goose.Provider, *sql.DB) error) (err error) {
	cfg, err := migrationConfig(url, opts...)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(ctx, migrateDeadline)
	defer cancel()
	db := stdlib.OpenDB(*cfg)
	defer func() { err = errors.Join(err, db.Close()) }()
	// Two deploys may migrate at once: the second waits, checking every second for a minute.
	locker, err := lock.NewPostgresSessionLocker(lock.WithLockTimeout(1, 60))
	if err != nil {
		return fmt.Errorf("migration lock: %w", err)
	}
	p, err := goose.NewProvider(goose.DialectPostgres, db, migrations.FS, goose.WithSessionLocker(locker))
	if err != nil {
		return fmt.Errorf("load migrations: %w", err)
	}
	return hideConnect(f(ctx, p, db))
}

// Migrate runs "up" (all pending migrations) or "down" (one step back).
func Migrate(ctx context.Context, url, command string, opts ...Option) error {
	return withProvider(ctx, url, opts, func(ctx context.Context, p *goose.Provider, _ *sql.DB) error {
		var err error
		switch command {
		case "up":
			_, err = p.Up(ctx)
		case "down":
			if _, err = p.Down(ctx); errors.Is(err, goose.ErrNoNextVersion) {
				err = nil // nothing to undo
			}
		default:
			return errors.New("unknown migrate command")
		}
		if err != nil {
			return fmt.Errorf("migrate %s: %w", command, err)
		}
		return nil
	})
}

// Version returns the database's migration version and the newest one this binary has. It
// writes nothing, not even goose's version table.
func Version(ctx context.Context, url string, opts ...Option) (current, target int64, err error) {
	err = withProvider(ctx, url, opts, func(ctx context.Context, p *goose.Provider, db *sql.DB) error {
		if sources := p.ListSources(); len(sources) > 0 {
			target = sources[len(sources)-1].Version
		}
		var exists bool
		if err := db.QueryRowContext(ctx, `SELECT to_regclass('goose_db_version') IS NOT NULL`).Scan(&exists); err != nil {
			return fmt.Errorf("read version: %w", err)
		}
		if !exists {
			return nil
		}
		var err error
		if current, err = p.GetDBVersion(ctx); err != nil {
			return fmt.Errorf("read version: %w", err)
		}
		return nil
	})
	return current, target, err
}
