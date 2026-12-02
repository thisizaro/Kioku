//go:build integration

// Package e2e runs the whole server, HTTP to Postgres, with a real MCP client.
package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thisizaro/kioku/internal/app"
	"github.com/thisizaro/kioku/internal/auth"
	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/httpserver"
	"github.com/thisizaro/kioku/internal/logging"
	"github.com/thisizaro/kioku/internal/mcpserver"
	"github.com/thisizaro/kioku/internal/srs"
	"github.com/thisizaro/kioku/internal/store/postgres"
	"github.com/thisizaro/kioku/internal/store/postgres/pgtest"
	"github.com/thisizaro/kioku/internal/web"
)

const pepper = "0123456789abcdef0123456789abcdef"

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

type harness struct {
	url   string
	toks  map[string]string // label to token of the first learner
	other string            // connector token of a second learner
	logs  *lockedBuffer
}

func start(t *testing.T) *harness {
	t.Helper()
	ctx := context.Background()
	url := pgtest.URL(t)
	if err := postgres.Migrate(ctx, url, "up"); err != nil {
		t.Fatal(err)
	}
	db, err := postgres.Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)
	svc := &auth.Service{DB: db, Pepper: pepper, Clock: clock.Real{}}
	_, toks, err := svc.CreateUser(ctx, "Aranya", "Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	_, other, err := svc.CreateUser(ctx, "Friend", "Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	logs := &lockedBuffer{}
	logger := logging.New(logs, slog.LevelInfo)
	lessons := app.NewLessons(db, clock.Real{}, srs.NewScheduler())
	dashboard := web.New(web.Options{Lessons: lessons, Tokens: svc.ForLabel(auth.LabelDashboard),
		Secret: []byte(pepper), Clock: clock.Real{}, Logger: logger})
	h := httpserver.New(httpserver.Options{
		AllowedHosts: []string{"127.0.0.1"}, Tokens: svc.ForLabel(auth.LabelConnector), Ready: db.Ping,
		MCP:    mcpserver.New("e2e", clock.Real{}, logger, mcpserver.WithLessons(lessons)),
		Logger: logger, Clock: clock.Real{}, Dashboard: dashboard,
	})
	srv := httptest.NewServer(h)
	t.Cleanup(srv.Close)
	return &harness{url: srv.URL, toks: toks, other: other[auth.LabelConnector], logs: logs}
}

func (h *harness) client(t *testing.T, token string) *mcp.ClientSession {
	t.Helper()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "1"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: h.url + "/mcp/u/" + token, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func call(t *testing.T, cs *mcp.ClientSession, name string, args any) (map[string]any, string) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		t.Fatalf("%s failed: %s", name, text)
	}
	b, _ := json.Marshal(res.StructuredContent)
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out, text
}

func TestEveryToolEndToEnd(t *testing.T) {
	h := start(t)
	cs := h.client(t, h.toks[auth.LabelConnector])
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil || len(tools.Tools) != 10 {
		t.Fatalf("%v %v", tools, err)
	}
	if res, err := cs.ListTools(context.Background(), nil); err != nil || res == nil {
		t.Fatal(err)
	}
	st, text := call(t, cs, "start_session", map[string]any{"mode": "voice"})
	sid := st["session_id"].(string)
	if !strings.Contains(text, "Lesson 1") || st["onboarding_needed"] != true {
		t.Errorf("start: %v\n%s", st, text)
	}
	if out, _ := call(t, cs, "add_words", map[string]any{"session_id": sid, "words": []map[string]any{
		{"word": "探す", "reading": "さがす", "meaning": "to look for"}}}); len(out["added"].([]any)) != 1 {
		t.Errorf("add: %v", out)
	}
	if out, _ := call(t, cs, "record_reviews", map[string]any{"session_id": sid, "reviews": []map[string]any{
		{"word": "探す", "result": "recalled"}}}); len(out["duplicates"].([]any)) != 1 {
		t.Errorf("a word taught in this lesson was graded: %v", out)
	}
	if out, _ := call(t, cs, "search_words", map[string]any{"query": "eat"}); out["total_words"] != 1.0 {
		t.Errorf("search: %v", out)
	}
	end := map[string]any{"session_id": sid, "summary": "First lesson.", "minutes": 7,
		"new_words": []map[string]any{{"word": "食べる", "reading": "たべる", "meaning": "to eat"}}}
	first, _ := call(t, cs, "end_session", end)
	again, _ := call(t, cs, "end_session", end)
	if first["saved"].(map[string]any)["words_added"] != 1.0 || again["saved"].(map[string]any)["words_added"] != 0.0 ||
		again["session_id"] != first["session_id"] || again["session"].(map[string]any)["minutes"] != 7.0 {
		t.Errorf("end twice: %v then %v", first, again)
	}
	if got, _ := call(t, cs, "search_words", map[string]any{"query": "taberu"}); len(got["results"].([]any)) != 1 {
		t.Errorf("search after end: %v", got)
	}
	logs := h.logs.String()
	if strings.Count(logs, `"message":"tool_call"`) != 7 || strings.Contains(logs, "探す") || strings.Contains(logs, h.toks[auth.LabelConnector]) {
		t.Errorf("logs: %s", logs)
	}
}

func TestLearnersAreIsolated(t *testing.T) {
	h := start(t)
	a, b := h.client(t, h.toks[auth.LabelConnector]), h.client(t, h.other)
	st, _ := call(t, a, "start_session", map[string]any{})
	call(t, a, "add_words", map[string]any{"words": []map[string]any{{"word": "秘密", "reading": "ひみつ", "meaning": "secret"}}})
	if out, _ := call(t, b, "search_words", map[string]any{"query": "秘密"}); out["total_words"] != 0.0 {
		t.Errorf("b sees a's words: %v", out)
	}
	res, err := b.CallTool(context.Background(), &mcp.CallToolParams{Name: "end_session",
		Arguments: map[string]any{"session_id": st["session_id"], "summary": "hijack"}})
	if err != nil || !res.IsError {
		t.Errorf("b closed a's lesson: %+v %v", res, err)
	}
	if out, _ := call(t, a, "start_session", map[string]any{}); out["resumed"] != true {
		t.Errorf("a's lesson was touched by b: %v", out)
	}
}

func TestDashboardTokenCannotUseTools(t *testing.T) {
	h := start(t)
	_, err := mcp.NewClient(&mcp.Implementation{Name: "e2e", Version: "1"}, nil).Connect(context.Background(),
		&mcp.StreamableClientTransport{Endpoint: h.url + "/mcp/u/" + h.toks[auth.LabelDashboard], DisableStandaloneSSE: true, MaxRetries: -1}, nil)
	if err == nil {
		t.Error("the dashboard token connected")
	}
}

func TestConcurrentEndSessions(t *testing.T) {
	h := start(t)
	cs := h.client(t, h.toks[auth.LabelConnector])
	call(t, cs, "start_session", map[string]any{})
	var wg sync.WaitGroup
	ids := make(chan string, 4)
	for range 4 {
		wg.Go(func() {
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "end_session", Arguments: map[string]any{
				"summary": "x", "new_words": []map[string]any{{"word": "同時", "reading": "どうじ", "meaning": "simultaneous"}}}})
			if err != nil || res.IsError {
				t.Errorf("%+v %v", res, err)
				return
			}
			ids <- res.StructuredContent.(map[string]any)["session_id"].(string)
		})
	}
	wg.Wait()
	close(ids)
	seen := map[string]bool{}
	for id := range ids {
		seen[id] = true
	}
	if len(seen) != 1 {
		t.Errorf("%d lessons from four retries", len(seen))
	}
	if out, _ := call(t, cs, "search_words", map[string]any{"query": "同時"}); out["total_words"] != 1.0 {
		t.Errorf("%v", out)
	}
}
