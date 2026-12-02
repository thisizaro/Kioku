//go:build integration

package main

import (
	"bytes"
	"context"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/store/postgres/pgtest"
)

const pepper = "0123456789abcdef0123456789abcdef"

var connectorURL = regexp.MustCompile(`https://kioku\.example/mcp/u/([A-Za-z0-9_-]{43})`)

func TestUserAndTokenCommands(t *testing.T) {
	vars := map[string]string{"DATABASE_URL": pgtest.URL(t), "TOKEN_PEPPER": pepper, "PUBLIC_BASE_URL": "https://kioku.example"}
	e := env(vars)
	ctx := context.Background()
	if err := run(ctx, []string{"migrate", "up"}, e, io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	var out, logs bytes.Buffer
	if err := run(ctx, []string{"user", "create", "--name", "Aranya"}, e, &out, &logs); err != nil {
		t.Fatal(err)
	}
	m := connectorURL.FindStringSubmatch(out.String())
	user := regexp.MustCompile(`user ([0-9a-f-]{36})`).FindStringSubmatch(out.String())
	if m == nil || user == nil || !strings.Contains(out.String(), "Asia/Kolkata") || !strings.Contains(out.String(), "dashboard token") {
		t.Fatalf("output %q", out.String())
	}
	first := m[1]
	if strings.Count(out.String(), first) != 1 {
		t.Error("the token was printed more than once")
	}
	out.Reset()
	if err := run(ctx, []string{"token", "rotate", "--user", user[1], "--label", "claude-connector"}, e, &out, &logs); err != nil {
		t.Fatal(err)
	}
	second := connectorURL.FindStringSubmatch(out.String())
	if second == nil || second[1] == first {
		t.Fatalf("output %q", out.String())
	}
	out.Reset()
	if err := run(ctx, []string{"token", "revoke", "--user", user[1], "--label", "claude-connector"}, e, &out, &logs); err != nil || !strings.Contains(out.String(), "revoked 1") {
		t.Errorf("%v %q", err, out.String())
	}
	for _, args := range [][]string{
		{"user", "create"}, {"user", "create", "--name", "A", "--tz", "Mars/Olympus"},
		{"token", "rotate", "--user", "not-a-uuid", "--label", "claude-connector"},
		{"token", "rotate", "--user", user[1], "--label", "admin"},
		{"token", "revoke", "--user", "00000000-0000-0000-0000-000000000001", "--label", "dashboard"},
	} {
		if err := run(ctx, args, e, io.Discard, io.Discard); err == nil {
			t.Errorf("%v accepted", args)
		}
	}
	vars["TOKEN_PEPPER"] = ""
	if err := run(ctx, []string{"user", "create", "--name", "A"}, env(vars), io.Discard, io.Discard); err == nil {
		t.Error("created a user without a pepper")
	}
	if strings.Contains(logs.String(), first) || strings.Contains(logs.String(), second[1]) {
		t.Error("a token reached the log stream")
	}
	_ = http.StatusOK
}

// serve must accept the connector token for MCP and refuse the dashboard token.
func TestServeAcceptsOnlyTheConnectorToken(t *testing.T) {
	vars := map[string]string{"DATABASE_URL": pgtest.URL(t), "TOKEN_PEPPER": pepper, "PORT": freePort(t)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	if err := run(ctx, []string{"migrate", "up"}, env(vars), io.Discard, io.Discard); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if err := run(ctx, []string{"user", "create", "--name", "A"}, env(vars), &out, io.Discard); err != nil {
		t.Fatal(err)
	}
	connector := regexp.MustCompile(`/mcp/u/([A-Za-z0-9_-]{43})`).FindStringSubmatch(out.String())[1]
	dashboard := regexp.MustCompile(`dashboard token \(shown once\): ([A-Za-z0-9_-]{43})`).FindStringSubmatch(out.String())[1]
	done := make(chan error, 1)
	go func() { done <- run(ctx, []string{"serve"}, env(vars), io.Discard, io.Discard) }()
	call := func(tok string) int {
		for range 100 {
			req, _ := http.NewRequestWithContext(ctx, "POST", "http://localhost:"+vars["PORT"]+"/mcp/u/"+tok,
				strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ping","arguments":{}}}`))
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Accept", "application/json, text/event-stream")
			resp, err := http.DefaultClient.Do(req)
			if err == nil {
				_ = resp.Body.Close()
				return resp.StatusCode
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("server never answered")
		return 0
	}
	if got := call(connector); got != 200 {
		t.Errorf("connector token: %d", got)
	}
	if got := call(dashboard); got != 401 {
		t.Errorf("dashboard token: %d", got)
	}
	// The dashboard takes the dashboard token and refuses the connector token.
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	login := func(tok string) (int, string) {
		req, err := http.NewRequestWithContext(ctx, "POST", "http://localhost:"+vars["PORT"]+"/app/login",
			strings.NewReader(url.Values{"token": {tok}}.Encode()))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := noRedirect.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode, resp.Header.Get("Set-Cookie")
	}
	if code, cookie := login(dashboard); code != http.StatusSeeOther || !strings.Contains(cookie, "kioku_session=") {
		t.Errorf("dashboard login: %d %q", code, cookie)
	}
	if code, _ := login(connector); code != http.StatusUnauthorized {
		t.Errorf("connector token on the dashboard: %d", code)
	}
	cancel()
	if err := <-done; err != nil {
		t.Error(err)
	}
}
