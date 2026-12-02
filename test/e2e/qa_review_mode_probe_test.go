//go:build integration

package e2e

import (
	"context"
	"log/slog"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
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
)

type shiftClock struct{ d time.Duration }

func (c *shiftClock) Now() time.Time { return time.Now().Add(c.d) }

// Carried over from M0: review_logs.mode must default to production and keep woven, and the
// session's mode and notes reach Postgres through end_session.
func TestProbe_ReviewModeReachesPostgres(t *testing.T) {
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
	clk := &shiftClock{}
	svc := &auth.Service{DB: db, Pepper: pepper, Clock: clock.Real{}}
	_, toks, err := svc.CreateUser(ctx, "Aranya", "Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	logger := logging.New(&lockedBuffer{}, slog.LevelInfo)
	srv := httptest.NewServer(httpserver.New(httpserver.Options{
		AllowedHosts: []string{"127.0.0.1"}, Tokens: svc.ForLabel(auth.LabelConnector), Ready: db.Ping,
		MCP:    mcpserver.New("e2e", clk, logger, mcpserver.WithLessons(app.NewLessons(db, clk, srs.NewScheduler()))),
		Logger: logger, Clock: clock.Real{},
	}))
	t.Cleanup(srv.Close)
	h := &harness{url: srv.URL}
	cs := h.client(t, toks[auth.LabelConnector])
	call(t, cs, "add_words", map[string]any{"words": []map[string]any{
		{"word": "探す", "reading": "さがす", "meaning": "to look for"}, {"word": "便利", "reading": "べんり", "meaning": "convenient"}}})
	call(t, cs, "end_session", map[string]any{"summary": "Day one.", "minutes": 5})
	clk.d = 48 * time.Hour
	out, _ := call(t, cs, "end_session", map[string]any{"summary": "Day three.", "mode": "voice", "english_switches": 0,
		"reviews": []map[string]any{{"word": "探す", "result": "recalled"}, {"word": "便利", "result": "failed", "mode": "woven"}}})
	if out["saved"].(map[string]any)["reviews"] != 2.0 {
		t.Fatalf("%v", out)
	}
	conn, err := pgx.Connect(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close(ctx) }()
	rows, err := conn.Query(ctx, `SELECT w.surface, r.mode, r.result FROM review_logs r JOIN cards c ON c.id = r.card_id
		JOIN words w ON w.id = c.word_id ORDER BY w.surface`)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for rows.Next() {
		var w, m, r string
		if err := rows.Scan(&w, &m, &r); err != nil {
			t.Fatal(err)
		}
		got[w] = m + "/" + r
	}
	if got["探す"] != "production/recalled" || got["便利"] != "woven/failed" || len(got) != 2 {
		t.Errorf("review_logs: %v", got)
	}
	var mode string
	var switches *int
	if err := conn.QueryRow(ctx, `SELECT mode, english_switches FROM sessions WHERE summary = 'Day three.'`).Scan(&mode, &switches); err != nil {
		t.Fatal(err)
	}
	if mode != "voice" || switches == nil || *switches != 0 {
		t.Errorf("session mode %q switches %v", mode, switches)
	}
}

// Four identical end_session calls with no lesson started (AC-4.2 and AC-4.3 at once): one
// lesson, one word, every reply names it.
func TestProbe_ConcurrentImplicitEnds(t *testing.T) {
	h := start(t)
	cs := h.client(t, h.toks[auth.LabelConnector])
	ids := make(chan string, 4)
	done := make(chan struct{}, 4)
	for range 4 {
		go func() {
			defer func() { done <- struct{}{} }()
			res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "end_session", Arguments: map[string]any{
				"summary": "x", "minutes": 5, "new_words": []map[string]any{{"word": "同時", "reading": "どうじ", "meaning": "simultaneous"}}}})
			if err != nil || res.IsError {
				t.Errorf("%+v %v", res, err)
				return
			}
			ids <- res.StructuredContent.(map[string]any)["session_id"].(string)
		}()
	}
	for range 4 {
		<-done
	}
	close(ids)
	seen := map[string]bool{}
	for id := range ids {
		seen[id] = true
	}
	if len(seen) != 1 {
		t.Errorf("%d lessons from four identical calls", len(seen))
	}
	if out, _ := call(t, cs, "search_words", map[string]any{"query": "同時"}); out["total_words"] != 1.0 {
		t.Errorf("%v", out)
	}
}
