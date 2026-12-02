//go:build integration

package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/store/postgres/pgtest"
)

func env(m map[string]string) func(string) string { return func(k string) string { return m[k] } }

func TestMigrateCommands(t *testing.T) {
	e := env(map[string]string{"DATABASE_URL": pgtest.URL(t)})
	for _, s := range []struct {
		cmd     string
		version int
	}{{"status", 0}, {"up", 4}, {"status", 4}, {"up", 4}, {"down", 3}, {"status", 3}, {"up", 4}} {
		var out bytes.Buffer
		if err := run(context.Background(), []string{"migrate", s.cmd}, e, io.Discard, &out); err != nil {
			t.Fatalf("%s: %v", s.cmd, err)
		}
		if want := fmt.Sprintf(`"version":%d,"target":4`, s.version); !strings.Contains(out.String(), want) {
			t.Errorf("%s: %s, want %s", s.cmd, out.String(), want)
		}
	}
}

func TestServeReadyz(t *testing.T) {
	for name, c := range map[string]struct {
		url  string
		code int
	}{"database up": {pgtest.URL(t), 200}, "database gone": {"postgres://u:p@127.0.0.1:1/d?sslmode=disable", 503}} {
		t.Run(name, func(t *testing.T) {
			ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			_, port, _ := net.SplitHostPort(ln.Addr().String())
			_ = ln.Close()
			ctx, cancel := context.WithCancel(context.Background())
			done := make(chan error, 1)
			go func() {
				done <- run(ctx, []string{"serve"}, env(map[string]string{"DATABASE_URL": c.url, "PORT": port}), io.Discard, &bytes.Buffer{})
			}()
			deadline := time.Now().Add(5 * time.Second)
			for {
				req, _ := http.NewRequestWithContext(ctx, "GET", "http://localhost:"+port+"/readyz", nil)
				resp, err := http.DefaultClient.Do(req)
				if err == nil {
					_ = resp.Body.Close()
					if resp.StatusCode != c.code {
						t.Errorf("status %d, want %d", resp.StatusCode, c.code)
					}
					break
				}
				if time.Now().After(deadline) {
					t.Fatal(err)
				}
			}
			cancel()
			if err := <-done; err != nil {
				t.Error(err)
			}
		})
	}
}
