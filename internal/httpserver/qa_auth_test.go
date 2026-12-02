package httpserver

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/logging"
	"github.com/thisizaro/kioku/internal/mcpserver"
)

func TestProbeBearerEdgeCases(t *testing.T) {
	h := handler(token, io.Discard)
	for _, c := range []struct {
		name, header string
		want         int
	}{
		{"upper case scheme", "BEARER " + token, 200},
		{"scheme only", "Bearer", 401},
		{"scheme and space", "Bearer ", 401},
		{"two spaces", "Bearer  " + token, 401},
		{"tab separator", "Bearer\t" + token, 401},
		{"token only", token, 401},
		{"prefix scheme", "Bearerx " + token, 401},
		{"token with suffix", "Bearer " + token + " extra", 401},
	} {
		r := httptest.NewRequestWithContext(context.Background(), "POST", "/mcp", strings.NewReader(toolCall))
		r.Host = "localhost"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		r.Header.Set("Authorization", c.header)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s: %d %s", c.name, w.Code, w.Body)
		}
	}
}

// Without RateLimitPerMin the default is 60: the 61st call in the same instant is refused,
// carries Retry-After, and another learner is unaffected.
func TestProbeDefaultLimitIs60(t *testing.T) {
	other := uuid.New()
	now := time.Date(2026, 12, 8, 18, 29, 59, 0, time.UTC) // 23:59:59 IST: the limit has no notion of days
	h := New(Options{
		AllowedHosts: []string{"localhost"}, Tokens: tokens{token: learner, "other": other},
		MCP: mcpserver.New("t", clock.Real{}, slog.New(slog.DiscardHandler)), Logger: slog.New(slog.DiscardHandler),
		Clock: movable{&now},
	})
	for i := 1; i <= 60; i++ {
		if w := request(h, "POST", "localhost", "/mcp/u/"+token, toolCall); w.Code != 200 {
			t.Fatalf("call %d: %d", i, w.Code)
		}
	}
	now = now.Add(time.Second / 2) // across IST midnight, half a token earned
	w := request(h, "POST", "localhost", "/mcp/u/"+token, toolCall)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" || strings.Contains(w.Body.String(), "now_utc") {
		t.Errorf("61st call: %d %v %s", w.Code, w.Header(), w.Body)
	}
	if w := request(h, "POST", "localhost", "/mcp/u/other", toolCall); w.Code != 200 {
		t.Errorf("another learner: %d", w.Code)
	}
	now = now.Add(time.Second / 2)
	if w := request(h, "POST", "localhost", "/mcp/u/"+token, toolCall); w.Code != 200 {
		t.Errorf("one call back after a second: %d", w.Code)
	}
}

// A refused call must not count: 429s and 401s leave the bucket alone.
func TestProbeRefusedRequestsDoNotSpendTheBucket(t *testing.T) {
	now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	h := New(Options{
		AllowedHosts: []string{"localhost"}, Tokens: tokens{token: learner}, RateLimitPerMin: 2,
		MCP: mcpserver.New("t", clock.Real{}, slog.New(slog.DiscardHandler)), Logger: slog.New(slog.DiscardHandler),
		Clock: movable{&now},
	})
	big := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ping","arguments":{"x":"` + strings.Repeat("a", 256<<10) + `"}}}`
	for _, c := range []struct {
		path, body string
		want       int
	}{
		{"/mcp/u/wrong", toolCall, 401}, {"/mcp/u/" + token, big, 413}, {"/mcp/u/" + token, "[" + toolCall + "]", 400},
		{"/mcp/u/" + token, toolCall, 200}, {"/mcp/u/" + token, toolCall, 200}, {"/mcp/u/" + token, toolCall, 429},
	} {
		if w := request(h, "POST", "localhost", c.path, c.body); w.Code != c.want {
			t.Errorf("%s %.40s: %d, want %d", c.path, c.body, w.Code, c.want)
		}
	}
}

type failing struct{ err error }

func (f failing) Resolve(context.Context, string) (uuid.UUID, error) { return uuid.UUID{}, f.err }

// A database failure is 503, not 401 (the client should retry), and the log names only types.
func TestProbeResolverFailureIs503AndNotLogged(t *testing.T) {
	var logs bytes.Buffer
	secret := "password=hunter2 " + token
	h := New(Options{
		AllowedHosts: []string{"localhost"}, Tokens: failing{errors.New(secret)},
		MCP: mcpserver.New("t", clock.Real{}, slog.New(slog.DiscardHandler)), Logger: logging.New(&logs, slog.LevelDebug),
		Clock: clock.Real{},
	})
	w := request(h, "POST", "localhost", "/mcp/u/"+token, toolCall)
	if w.Code != 503 || strings.Contains(w.Body.String(), "hunter2") {
		t.Errorf("%d %s", w.Code, w.Body)
	}
	if !strings.Contains(logs.String(), "token lookup failed") || strings.Contains(logs.String(), "hunter2") || strings.Contains(logs.String(), token) {
		t.Errorf("logs %s", logs.String())
	}
}

// The user is attached to the request: a stateless server must not reuse another learner.
func TestProbeEachRequestCarriesItsOwnUser(t *testing.T) {
	other := uuid.New()
	var logs bytes.Buffer
	h := New(Options{
		AllowedHosts: []string{"localhost"}, Tokens: tokens{token: learner, "other": other},
		MCP: mcpserver.New("t", clock.Real{}, logging.New(&logs, slog.LevelDebug)), Logger: slog.New(slog.DiscardHandler),
		Clock: clock.Real{},
	})
	for _, c := range []struct {
		tok string
		id  uuid.UUID
	}{{token, learner}, {"other", other}, {token, learner}} {
		logs.Reset()
		request(h, "POST", "localhost", "/mcp/u/"+c.tok, toolCall)
		if !strings.Contains(logs.String(), `"user_id":"`+c.id.String()+`"`) {
			t.Errorf("%s: logs %s", c.tok, logs.String())
		}
	}
}
