// Package mcpserver defines Kioku's MCP tools and the instructions sent to Claude.
package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thisizaro/kioku/internal/logging"
)

const instructions = "Kioku is the learner's long-term memory for Japanese. " +
	"This is a connection test: call ping when asked whether Kioku is reachable."

var ist = time.FixedZone("IST", 5*60*60+30*60)

type pingIn struct{}

type pingOut struct {
	NowUTC string `json:"now_utc"`
	NowIST string `json:"now_ist"`
}

// New returns an MCP server. now supplies the current time.
func New(version string, now func() time.Time, l *slog.Logger) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "kioku", Version: version},
		&mcp.ServerOptions{Instructions: instructions})
	s.AddReceivingMiddleware(recoverPanics(l))
	mcp.AddTool(s, &mcp.Tool{
		Name:        "ping",
		Title:       "Check the connection",
		Description: "Returns the server time in UTC and IST.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(context.Context, *mcp.CallToolRequest, pingIn) (*mcp.CallToolResult, pingOut, error) {
		t := now()
		return nil, pingOut{
			NowUTC: t.UTC().Format(time.RFC3339),
			NowIST: t.In(ist).Format(time.RFC3339),
		}, nil
	})
	return s
}

// recoverPanics keeps one failing call from stopping the process: the SDK runs handlers on
// their own goroutines, where HTTP middleware cannot recover.
func recoverPanics(l *slog.Logger) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (res mcp.Result, err error) {
			defer func() {
				if v := recover(); v != nil {
					l.ErrorContext(ctx, "mcp panic", "method", method,
						"panic", fmt.Sprintf("%T", v), "stack", logging.PanicStack())
					res, err = nil, errors.New("internal error")
				}
			}()
			return next(ctx, method, req)
		}
	}
}
