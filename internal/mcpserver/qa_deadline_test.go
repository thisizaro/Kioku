package mcpserver

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The default deadline is 25s (PLAN T1.3, below the 30s write timeout); New must keep it.
func TestProbeDefaultDeadlineIs25s(t *testing.T) {
	s, reg := newServer("test", &stepClock{}, discard())
	var left time.Duration
	var had bool
	addTool(reg, &mcp.Tool{Name: "probe", Description: "d"}, func(ctx context.Context, _ probeIn) (string, probeOut, error) {
		var d time.Time
		d, had = ctx.Deadline()
		left = time.Until(d)
		return "ok", probeOut{OK: true}, nil
	})
	srv := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true}))
	defer srv.Close()
	ctx := context.Background()
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: srv.URL, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	if _, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "probe", Arguments: probeIn{Word: "x"}}); err != nil {
		t.Fatal(err)
	}
	if !had || left <= 20*time.Second || left > 25*time.Second {
		t.Errorf("deadline in %v (set %v), want 25s", left, had)
	}
}
