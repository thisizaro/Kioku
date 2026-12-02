package auth

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

const pepper = "0123456789abcdef0123456789abcdef"

func TestGenerate(t *testing.T) {
	seen := map[string]bool{}
	for range 100 {
		tok, err := Generate()
		if err != nil || len(tok) != 43 || strings.Trim(tok, "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_") != "" {
			t.Fatalf("%q %v", tok, err)
		}
		if seen[tok] {
			t.Fatal("repeated token")
		}
		seen[tok] = true
	}
}

// A known HMAC-SHA256 value, computed independently with: printf %s abc | openssl dgst -sha256 -hmac key
func TestHashMatchesHMACSHA256(t *testing.T) {
	if got := Hash("key", "abc"); got != "9c196e32dc0175f86f4b1cb89289d6619de6bee699e4c378e68309ed97a1a6ab" {
		t.Errorf("got %s", got)
	}
	if Hash(pepper, "abc") == Hash(pepper+"x", "abc") {
		t.Error("the pepper does not change the hash")
	}
}

type fixture struct {
	db      *memstore.DB
	now     time.Time
	service *Service
}

type movable struct{ t *time.Time }

func (m movable) Now() time.Time { return *m.t }

func setup(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{db: memstore.New(), now: time.Date(2026, 12, 8, 18, 20, 0, 0, time.UTC)}
	f.service = &Service{DB: f.db, Pepper: pepper, Clock: movable{&f.now}}
	return f
}

func lastUsed(t *testing.T, f *fixture, tok string) time.Time {
	t.Helper()
	var got store.Token
	err := f.db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		var err error
		got, err = tx.TokenByHash(ctx, Hash(pepper, tok))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return got.LastUsedAt
}

func TestCreateUserAndResolve(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	id, toks, err := f.service.CreateUser(ctx, "Aranya", "Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	if len(toks) != 2 || toks[LabelConnector] == "" || toks[LabelDashboard] == "" || toks[LabelConnector] == toks[LabelDashboard] {
		t.Fatalf("tokens %v", toks)
	}
	for label, tok := range toks {
		got, err := f.service.Resolve(ctx, tok, label)
		if err != nil || got != id {
			t.Errorf("%s: %v %v", label, got, err)
		}
	}
	if _, err := f.service.Resolve(ctx, toks[LabelDashboard], LabelConnector); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("the dashboard token opened MCP: %v", err)
	}
	err = f.db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.TokenByHash(ctx, toks[LabelConnector]); !errors.Is(err, store.ErrNotFound) {
			t.Error("the raw token was stored")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = f.db.InTx(ctx, func(ctx context.Context, tx store.Tx) error { return tx.CreateProfile(ctx, id) })
	if !errors.Is(err, store.ErrDuplicate) {
		t.Errorf("profile was not created: %v", err)
	}
}

func TestCreateUserRejectsBadInput(t *testing.T) {
	f := setup(t)
	for name, c := range map[string][2]string{
		"no name": {"", "Asia/Kolkata"}, "long name": {strings.Repeat("あ", 81), "Asia/Kolkata"},
		"bad zone": {"A", "Mars/Olympus"}, "local zone": {"A", "Local"},
	} {
		if _, _, err := f.service.CreateUser(context.Background(), c[0], c[1]); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestResolveRejects(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, toks, err := f.service.CreateUser(ctx, "A", "Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.Revoke(ctx, mustUser(t, f, toks[LabelConnector]), LabelDashboard); err != nil {
		t.Fatal(err)
	}
	for name, tok := range map[string]string{
		"unknown": strings.Repeat("a", 43), "empty": "", "prefix": toks[LabelConnector][:42],
	} {
		if _, err := f.service.Resolve(ctx, tok, LabelConnector); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, tok := range map[string]string{"revoked": toks[LabelDashboard]} {
		if _, err := f.service.Resolve(ctx, tok, LabelDashboard); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%s: %v", name, err)
		}
	}
	other := &Service{DB: f.db, Pepper: pepper + "x", Clock: f.service.Clock}
	if _, err := other.Resolve(ctx, toks[LabelConnector], LabelConnector); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("another pepper accepted the token: %v", err)
	}
}

func mustUser(t *testing.T, f *fixture, tok string) uuid.UUID {
	t.Helper()
	id, err := f.service.Resolve(context.Background(), tok, LabelConnector)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestLastUsedAtMostOnceAMinute(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	_, toks, err := f.service.CreateUser(ctx, "A", "Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	tok := toks[LabelConnector]
	start := f.now
	for _, step := range []struct {
		after time.Duration
		want  time.Duration
	}{{0, 0}, {30 * time.Second, 0}, {time.Minute, time.Minute}, {time.Minute + time.Second, time.Minute}} {
		f.now = start.Add(step.after)
		mustUser(t, f, tok)
		if got := lastUsed(t, f, tok); !got.Equal(start.Add(step.want)) {
			t.Errorf("at +%v: last used %v, want +%v", step.after, got, step.want)
		}
	}
}

func TestRotateReplacesOnlyItsLabel(t *testing.T) {
	f := setup(t)
	ctx := context.Background()
	id, toks, err := f.service.CreateUser(ctx, "A", "Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	fresh, err := f.service.Rotate(ctx, id, LabelConnector)
	if err != nil || fresh == toks[LabelConnector] {
		t.Fatalf("%q %v", fresh, err)
	}
	if _, err := f.service.Resolve(ctx, toks[LabelConnector], LabelConnector); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("the old token still works: %v", err)
	}
	for tok, label := range map[string]string{fresh: LabelConnector, toks[LabelDashboard]: LabelDashboard} {
		if got, err := f.service.Resolve(ctx, tok, label); err != nil || got != id {
			t.Errorf("%s: %v %v", label, got, err)
		}
	}
	if _, err := f.service.Rotate(ctx, uuid.New(), LabelConnector); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("rotate for a missing user: %v", err)
	}
	if _, err := f.service.Rotate(ctx, id, "something-else"); err == nil {
		t.Error("unknown label accepted")
	}
	if n, err := f.service.Revoke(ctx, id, LabelConnector); err != nil || n != 1 {
		t.Errorf("revoke %d %v", n, err)
	}
}

func TestUserContext(t *testing.T) {
	id := uuid.New()
	if got, ok := UserID(WithUser(context.Background(), id)); !ok || got != id {
		t.Error(got)
	}
	if _, ok := UserID(context.Background()); ok {
		t.Error("a user without WithUser")
	}
}

var _ clock.Clock = movable{}

// countingDB fails the test if a transaction starts, and can block until the context ends.
type countingDB struct {
	store.DB
	calls int
	block bool
}

func (c *countingDB) InTx(ctx context.Context, f func(context.Context, store.Tx) error) error {
	c.calls++
	if c.block {
		<-ctx.Done()
		return ctx.Err()
	}
	return c.DB.InTx(ctx, f)
}

func TestMalformedTokensNeverReachTheDatabase(t *testing.T) {
	db := &countingDB{DB: memstore.New()}
	s := &Service{DB: db, Pepper: pepper, Clock: clock.Real{}}
	for _, tok := range []string{"", "short", strings.Repeat("a", 42), strings.Repeat("a", 44), strings.Repeat("a", 42) + "/", strings.Repeat("a", 42) + "="} {
		if _, err := s.Resolve(context.Background(), tok, LabelConnector); !errors.Is(err, ErrUnauthorized) {
			t.Errorf("%q: %v", tok, err)
		}
	}
	if db.calls != 0 {
		t.Errorf("%d transactions for malformed tokens", db.calls)
	}
}

func TestResolveHasADeadline(t *testing.T) {
	s := &Service{DB: &countingDB{DB: memstore.New(), block: true}, Pepper: pepper, Clock: clock.Real{}, Timeout: 30 * time.Millisecond}
	start := time.Now()
	_, err := s.Resolve(context.Background(), strings.Repeat("a", 43), LabelConnector)
	if !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > time.Second {
		t.Errorf("%v after %v", err, time.Since(start))
	}
}

func TestForLabel(t *testing.T) {
	f := setup(t)
	id, toks, err := f.service.CreateUser(context.Background(), "A", "Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	r := f.service.ForLabel(LabelConnector)
	if got, err := r.Resolve(context.Background(), toks[LabelConnector]); err != nil || got != id {
		t.Errorf("%v %v", got, err)
	}
	if _, err := r.Resolve(context.Background(), toks[LabelDashboard]); !errors.Is(err, ErrUnauthorized) {
		t.Errorf("%v", err)
	}
}
