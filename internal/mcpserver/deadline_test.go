package mcpserver

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestDeadlineReachesTheToolOverHTTP(t *testing.T) {
	s, reg := newServer("test", &stepClock{}, discard(), WithDeadline(50*time.Millisecond))
	addTool(reg, &mcp.Tool{Name: "probe", Description: "d"}, func(ctx context.Context, _ probeIn) (string, probeOut, error) {
		select {
		case <-ctx.Done():
			return "", probeOut{}, ctx.Err()
		case <-time.After(5 * time.Second):
			return "too late", probeOut{}, nil
		}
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
	start := time.Now()
	res, err := cs.CallTool(ctx, &mcp.CallToolParams{Name: "probe", Arguments: probeIn{Word: "x"}})
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the tool ran for %v", took)
	}
	if err != nil || !res.IsError {
		t.Errorf("%+v %v", res, err)
	}
}

func discard() *slog.Logger { return slog.New(slog.DiscardHandler) }
