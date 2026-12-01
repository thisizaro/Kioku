package mcpserver

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thisizaro/kioku/internal/clock"
)

func TestToolPanicBecomesAnErrorAndServerSurvives(t *testing.T) {
	var logs bytes.Buffer
	boom := true
	s, reg := newServer("test", clock.Real{}, slog.New(slog.NewJSONHandler(&logs, nil)))
	addTool(reg, &mcp.Tool{Name: "probe", Description: "d"}, func(context.Context, probeIn) (string, probeOut, error) {
		if boom {
			panic("learner text")
		}
		return "fine", probeOut{OK: true}, nil
	})
	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	ss, err := s.Connect(ctx, st, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ss.Close() }()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	if _, err = cs.CallTool(ctx, &mcp.CallToolParams{Name: "probe", Arguments: probeIn{Word: "x"}}); err == nil || strings.Contains(err.Error(), "learner text") {
		t.Errorf("err = %v", err)
	}
	if !strings.Contains(logs.String(), "panic") || strings.Contains(logs.String(), "learner text") {
		t.Errorf("logs: %s", logs.String())
	}
	boom = false
	if _, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "probe", Arguments: probeIn{Word: "x"}}); err != nil {
		t.Errorf("server did not survive: %v", err)
	}
}

func TestPingAtISTMidnight(t *testing.T) {
	for utc, want := range map[string]string{
		"2026-12-08T18:29:59Z": "2026-12-08T23:59:59+05:30",
		"2026-12-08T18:30:00Z": "2026-12-09T00:00:00+05:30",
	} {
		now, err := time.Parse(time.RFC3339, utc)
		if err != nil {
			t.Fatal(err)
		}
		ctx := context.Background()
		st, ct := mcp.NewInMemoryTransports()
		s := New("t", clockFunc(func() time.Time { return now.In(time.FixedZone("x", -8*3600)) }), slog.New(slog.DiscardHandler))
		if _, err := s.Connect(ctx, st, nil); err != nil {
			t.Fatal(err)
		}
		c, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, ct, nil)
		if err != nil {
			t.Fatal(err)
		}
		tools, err := c.ListTools(ctx, nil)
		if err != nil || len(tools.Tools) != 1 || !tools.Tools[0].Annotations.ReadOnlyHint {
			t.Fatalf("read-only hint: %v %v", tools, err)
		}
		r, err := c.CallTool(ctx, &mcp.CallToolParams{Name: "ping"})
		if err != nil {
			t.Fatal(err)
		}
		if text := r.Content[0].(*mcp.TextContent).Text; !strings.Contains(text, utc) || !strings.Contains(text, want) {
			t.Errorf("text %q", text)
		}
		m, _ := r.StructuredContent.(map[string]any)
		if m["now_utc"] != utc || m["now_ist"] != want {
			t.Errorf("%v", m)
		}
		_ = c.Close()
	}
}

type clockFunc func() time.Time

func (f clockFunc) Now() time.Time { return f() }
