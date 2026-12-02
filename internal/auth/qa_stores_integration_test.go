//go:build integration

package auth_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/auth"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
	"github.com/thisizaro/kioku/internal/store/postgres"
	"github.com/thisizaro/kioku/internal/store/postgres/pgtest"
)

const pepper = "0123456789abcdef0123456789abcdef"

type movable struct{ t *time.Time }

func (m movable) Now() time.Time { return *m.t }

func stores(t *testing.T) map[string]func(t *testing.T) store.DB {
	return map[string]func(t *testing.T) store.DB{
		"memstore": func(*testing.T) store.DB { return memstore.New() },
		"postgres": func(t *testing.T) store.DB {
			url, schema := pgtest.Schema(t)
			ctx := context.Background()
			if err := postgres.Migrate(ctx, url, "up", postgres.WithSchema(schema)); err != nil {
				t.Fatal(err)
			}
			db, err := postgres.Open(ctx, url, postgres.WithSchema(schema))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(db.Close)
			return db
		},
	}
}

// failingDB fails CreateToken for one label, after the user and profile were written.
type failingDB struct {
	store.DB
	label string
	user  *uuid.UUID // the id CreateUser wrote
}

type failingTx struct {
	store.Tx
	label string
	user  *uuid.UUID
}

func (d failingDB) InTx(ctx context.Context, f func(context.Context, store.Tx) error) error {
	return d.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return f(ctx, failingTx{tx, d.label, d.user}) })
}

func (t failingTx) CreateUser(ctx context.Context, u store.User) error {
	*t.user = u.ID
	return t.Tx.CreateUser(ctx, u)
}

func (t failingTx) CreateToken(ctx context.Context, tok store.Token) error {
	if tok.Label == t.label {
		return errors.New("injected")
	}
	return t.Tx.CreateToken(ctx, tok)
}

func TestProbeAuthOnBothStores(t *testing.T) {
	for name, open := range stores(t) {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			now := time.Date(2026, 12, 8, 18, 29, 59, 999999999, time.UTC) // 23:59:59.999999999 IST
			db := open(t)
			svc := &auth.Service{DB: db, Pepper: pepper, Clock: movable{&now}}

			t.Run("create rolls back as one", func(t *testing.T) {
				var written uuid.UUID
				bad := &auth.Service{DB: failingDB{db, auth.LabelDashboard, &written}, Pepper: pepper, Clock: movable{&now}}
				if _, _, err := bad.CreateUser(ctx, "A", "Asia/Kolkata"); err == nil || written == (uuid.UUID{}) {
					t.Fatalf("injected failure ignored: %v", err)
				}
				// The user, its profile and the connector token written before the failure are gone.
				err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
					if _, err := tx.LockUser(ctx, written); !errors.Is(err, store.ErrNotFound) {
						t.Errorf("user left behind: %v", err)
					}
					if n, err := tx.RevokeTokens(ctx, written, auth.LabelConnector, now); err != nil || n != 0 {
						t.Errorf("connector token left behind: %d %v", n, err)
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			})

			a, toksA, err := svc.CreateUser(ctx, "A", "Asia/Kolkata")
			if err != nil {
				t.Fatal(err)
			}
			b, toksB, err := svc.CreateUser(ctx, "B", "Asia/Tokyo")
			if err != nil {
				t.Fatal(err)
			}

			t.Run("cross user", func(t *testing.T) {
				if n, err := svc.Revoke(ctx, a, auth.LabelConnector); err != nil || n != 1 {
					t.Fatalf("%d %v", n, err)
				}
				if n, err := svc.Revoke(ctx, a, auth.LabelConnector); err != nil || n != 0 {
					t.Errorf("revoke twice: %d %v", n, err)
				}
				if _, err := svc.Resolve(ctx, toksA[auth.LabelConnector], auth.LabelConnector); !errors.Is(err, auth.ErrUnauthorized) {
					t.Errorf("revoked token: %v", err)
				}
				if got, err := svc.Resolve(ctx, toksB[auth.LabelConnector], auth.LabelConnector); err != nil || got != b {
					t.Errorf("B after A's revoke: %v %v", got, err)
				}
			})

			t.Run("rotate after revoke and concurrently", func(t *testing.T) {
				var wg sync.WaitGroup
				fresh := make([]string, 4)
				for i := range fresh {
					wg.Add(1)
					go func() {
						defer wg.Done()
						tok, err := svc.Rotate(ctx, a, auth.LabelConnector)
						if err != nil {
							t.Error(err)
						}
						fresh[i] = tok
					}()
				}
				wg.Wait()
				valid := 0
				for _, tok := range fresh {
					if id, err := svc.Resolve(ctx, tok, auth.LabelConnector); err == nil && id == a {
						valid++
					}
				}
				if valid != 1 {
					t.Errorf("%d connector tokens valid after concurrent rotation, want 1", valid)
				}
			})

			t.Run("unknown user", func(t *testing.T) {
				if _, err := svc.Revoke(ctx, uuid.New(), auth.LabelDashboard); !errors.Is(err, store.ErrNotFound) {
					t.Errorf("revoke: %v", err)
				}
				if _, err := svc.Rotate(ctx, uuid.New(), auth.LabelDashboard); !errors.Is(err, store.ErrNotFound) {
					t.Errorf("rotate: %v", err)
				}
			})
		})
	}
}
