//go:build integration

package main

import (
	"bytes"
	"context"
	"io"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/thisizaro/kioku/internal/auth"
	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/store/postgres"
	"github.com/thisizaro/kioku/internal/store/postgres/pgtest"
)

const probePepper = "abcdef0123456789abcdef0123456789"

func TestProbeCLITokensAreHashedAndWork(t *testing.T) {
	url := pgtest.URL(t)
	e := env(map[string]string{"DATABASE_URL": url, "TOKEN_PEPPER": probePepper, "PUBLIC_BASE_URL": "https://kioku.example"})
	ctx := context.Background()
	if err := run(ctx, []string{"migrate", "up"}, e, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(ctx, []string{"user", "create", "--name", "名前 with spaces", "--tz", "Asia/Tokyo"}, e, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	conn := regexp.MustCompile(`/mcp/u/([A-Za-z0-9_-]{43})\n`).FindStringSubmatch(out.String())
	dash := regexp.MustCompile(`dashboard token \(shown once\): ([A-Za-z0-9_-]{43})\n`).FindStringSubmatch(out.String())
	if conn == nil || dash == nil {
		t.Fatalf("output %q", out.String())
	}
	db, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	svc := &auth.Service{DB: db, Pepper: probePepper, Clock: clock.Real{}}
	for tok, label := range map[string]string{conn[1]: auth.LabelConnector, dash[1]: auth.LabelDashboard} {
		if _, err := svc.Resolve(ctx, tok, label); err != nil {
			t.Errorf("printed token does not resolve: %v", err)
		}
	}
	pg, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pg.Close(ctx) }()
	var rows, leaks, hashed int
	var profiles int
	err = pg.QueryRow(ctx, `SELECT count(*),
		count(*) FILTER (WHERE t::text LIKE '%' || $1 || '%' OR t::text LIKE '%' || $2 || '%'),
		count(*) FILTER (WHERE token_hash IN ($3, $4)),
		(SELECT count(*) FROM learner_profiles)
		FROM api_tokens t`, conn[1], dash[1], auth.Hash(probePepper, conn[1]), auth.Hash(probePepper, dash[1])).Scan(&rows, &leaks, &hashed, &profiles)
	if err != nil {
		t.Fatal(err)
	}
	if rows != 2 || leaks != 0 || hashed != 2 || profiles != 1 {
		t.Errorf("rows %d, raw tokens stored %d, hashed %d, profiles %d", rows, leaks, hashed, profiles)
	}
	var lastUsed *time.Time
	if err := pg.QueryRow(ctx, `SELECT last_used_at FROM api_tokens WHERE token_hash = $1`, auth.Hash(probePepper, conn[1])).Scan(&lastUsed); err != nil || lastUsed == nil {
		t.Errorf("last_used_at not set after Resolve: %v %v", lastUsed, err)
	}

	for _, args := range [][]string{
		{"user", "create", "--name", "A", "extra"},
		{"user", "create", "--name"},
		{"user", "create", "--name", strings.Repeat("x", 81)},
		{"user", "create", "--name", "A", "--tz", ""},
		{"user", "create", "--name", "A", "--tz", "Local"},
		{"token", "rotate", "--label", "claude-connector"},
		{"token", "frobnicate"},
		{"user"},
	} {
		var o bytes.Buffer
		if err := run(ctx, args, e, &o, io.Discard); err == nil {
			t.Errorf("%q accepted: %s", args, o.String())
		}
		if regexp.MustCompile(`[A-Za-z0-9_-]{43}`).MatchString(o.String()) {
			t.Errorf("%q printed something token-like: %s", args, o.String())
		}
	}
	var users int
	if err := pg.QueryRow(ctx, `SELECT count(*) FROM users`).Scan(&users); err != nil || users != 1 {
		t.Errorf("users %d %v: a rejected command wrote a user", users, err)
	}
}

func TestProbeRotateDashboardPrintsNoURL(t *testing.T) {
	url := pgtest.URL(t)
	e := env(map[string]string{"DATABASE_URL": url, "TOKEN_PEPPER": probePepper, "PUBLIC_BASE_URL": "https://kioku.example"})
	ctx := context.Background()
	if err := run(ctx, []string{"migrate", "up"}, e, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(ctx, []string{"user", "create", "--name", "A"}, e, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	user := regexp.MustCompile(`user ([0-9a-f-]{36})`).FindStringSubmatch(out.String())
	out.Reset()
	if err := run(ctx, []string{"token", "rotate", "--user", user[1], "--label", "dashboard"}, e, &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), "/mcp/u/") || !regexp.MustCompile(`dashboard token \(shown once\): [A-Za-z0-9_-]{43}\n$`).MatchString(out.String()) {
		t.Errorf("output %q", out.String())
	}
}
