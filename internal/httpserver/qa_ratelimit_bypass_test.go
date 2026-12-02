package httpserver

import (
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/mcpserver"
)

// The SDK decodes JSON-RPC case-sensitively and reads only the first JSON value; isToolCall
// uses encoding/json, which matches keys case-insensitively and rejects trailing data. A body
// the SDK runs as tools/call must always be counted.
func TestQA_RateLimitBypass(t *testing.T) {
	const args = `"params":{"name":"ping","arguments":{}}`
	for name, body := range map[string]string{
		"case variant key": `{"jsonrpc":"2.0","id":1,"method":"tools/call",` + args + `,"METHOD":"x"}`,
		"trailing garbage": `{"jsonrpc":"2.0","id":1,"method":"tools/call",` + args + `} x`,
		"two values":       `{"jsonrpc":"2.0","id":1,"method":"tools/call",` + args + `}{}`,
	} {
		t.Run(name, func(t *testing.T) {
			now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
			h := New(Options{
				AllowedHosts: []string{"localhost"}, Tokens: tokens{token: learner}, RateLimitPerMin: 1,
				MCP: mcpserver.New("t", clock.Real{}, slog.New(slog.DiscardHandler)), Logger: slog.New(slog.DiscardHandler),
				Clock: movable{&now},
			})
			ran := 0
			for range 3 {
				w := request(h, "POST", "localhost", "/mcp/u/"+token, body)
				if w.Code == 200 && strings.Contains(w.Body.String(), "now_utc") {
					ran++
				}
			}
			if ran > 1 {
				t.Errorf("limit 1 per minute, but the tool ran %d times", ran)
			}
		})
	}
}
