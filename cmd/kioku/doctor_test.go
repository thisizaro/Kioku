package main

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const goodPepper = "abcdefghijklmnopqrstuvwxyzABCDEF0123456789"

func prodEnv(extra map[string]string) func(string) string {
	m := map[string]string{
		"KIOKU_ENV":       "production",
		"ALLOWED_HOSTS":   "kioku.example.com",
		"DATABASE_URL":    "postgres://u:p@db/kioku?sslmode=disable",
		"TOKEN_PEPPER":    goodPepper,
		"SESSION_SECRET":  goodPepper,
		"PUBLIC_BASE_URL": "https://kioku.example.com",
	}
	for k, v := range extra {
		m[k] = v
	}
	return func(k string) string { return m[k] }
}

func TestDoctorChecks(t *testing.T) {
	current := func(c, tg int64, err error) func(context.Context, string) (int64, int64, error) {
		return func(context.Context, string) (int64, int64, error) { return c, tg, err }
	}
	health := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer health.Close()
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"ok":false}`))
	}))
	defer bad.Close()

	tests := []struct {
		name     string
		env      func(string) string
		args     []string
		version  func(context.Context, string) (int64, int64, error)
		wantFail bool
		want     []string
		notWant  []string
	}{
		{name: "all good with url", env: prodEnv(nil), args: []string{"--url", health.URL}, version: current(6, 6, nil),
			want: []string{"ok       configuration", "ok       public address", "ok       database", "ok       server"}},
		{name: "default url is PUBLIC_BASE_URL and a closed port is a problem", env: prodEnv(map[string]string{"ALLOWED_HOSTS": "127.0.0.1", "PUBLIC_BASE_URL": "https://127.0.0.1:1"}), version: current(6, 6, nil),
			wantFail: true, want: []string{"problem  server"}},
		{name: "bad config lists settings", env: prodEnv(map[string]string{"TOKEN_PEPPER": "short"}), args: []string{"--url", health.URL}, version: current(6, 6, nil),
			wantFail: true, want: []string{"problem  configuration", "TOKEN_PEPPER", "Next:"}, notWant: []string{"short"}},
		{name: "bad config elsewhere skips the address check", env: prodEnv(map[string]string{"TOKEN_PEPPER": "short"}), args: []string{"--url", health.URL}, version: current(6, 6, nil),
			wantFail: true, want: []string{"problem  configuration", "public address: skipped: fix the configuration first"}, notWant: []string{"not an https address", "problem  public address"}},
		{name: "bad PUBLIC_BASE_URL still fails the address check", env: prodEnv(map[string]string{"PUBLIC_BASE_URL": "ftp://kioku.example.com"}), args: []string{"--url", health.URL}, version: current(6, 6, nil),
			wantFail: true, want: []string{"problem  configuration", "problem  public address", "not an https address"}},
		{name: "host not allowed", env: prodEnv(map[string]string{"ALLOWED_HOSTS": "other.example.com"}), args: []string{"--url", health.URL}, version: current(6, 6, nil),
			wantFail: true, want: []string{"problem  public address", "ALLOWED_HOSTS"}},
		{name: "http address", env: prodEnv(map[string]string{"KIOKU_ENV": "development", "PUBLIC_BASE_URL": "http://kioku.example.com"}), args: []string{"--url", health.URL}, version: current(6, 6, nil),
			wantFail: true, want: []string{"problem  public address", "https"}},
		{name: "migrations behind", env: prodEnv(nil), args: []string{"--url", health.URL}, version: current(4, 6, nil),
			wantFail: true, want: []string{"problem  database", "migrate up"}},
		{name: "database down never prints the password", env: prodEnv(nil), args: []string{"--url", health.URL}, version: current(0, 0, errors.New("dial postgres://u:p@db failed")),
			wantFail: true, want: []string{"problem  database", "Next:"}, notWant: []string{"u:p@"}},
		{name: "health not ok", env: prodEnv(nil), args: []string{"--url", bad.URL}, version: current(6, 6, nil),
			wantFail: true, want: []string{"problem  server", "Next:"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var out bytes.Buffer
			err := doctor(context.Background(), tt.args, tt.env, &out, tt.version, http.DefaultClient)
			if (err != nil) != tt.wantFail {
				t.Errorf("err %v, wantFail %v\n%s", err, tt.wantFail, out.String())
			}
			for _, w := range tt.want {
				if !strings.Contains(out.String(), w) {
					t.Errorf("missing %q in\n%s", w, out.String())
				}
			}
			for _, w := range tt.notWant {
				if strings.Contains(out.String(), w) {
					t.Errorf("must not contain %q in\n%s", w, out.String())
				}
			}
		})
	}
}

func TestDoctorUsage(t *testing.T) {
	err := run(context.Background(), []string{"doctor", "extra"}, func(string) string { return "" }, &bytes.Buffer{}, &bytes.Buffer{})
	if !errors.Is(err, errUsage) {
		t.Errorf("got %v", err)
	}
}
