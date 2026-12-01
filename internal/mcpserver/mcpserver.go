// Package mcpserver defines Kioku's MCP tools and the instructions sent to Claude.
package mcpserver

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thisizaro/kioku/internal/clock"
)

const instructions = "Kioku is the learner's long-term memory for Japanese. " +
	"This is a connection test: call ping when asked whether Kioku is reachable."

var ist = time.FixedZone("IST", 5*60*60+30*60)

type pingIn struct{}

func (pingIn) Validate() error { return nil }

type pingOut struct {
	NowUTC string `json:"now_utc"`
	NowIST string `json:"now_ist"`
}

// New returns the MCP server with every tool.
func New(version string, c clock.Clock, l *slog.Logger) *mcp.Server {
	s, reg := newServer(version, c, l)
	addTool(reg, &mcp.Tool{
		Name:        "ping",
		Title:       "Check the connection",
		Description: "Returns the server time in UTC and IST.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true},
	}, func(context.Context, pingIn) (string, pingOut, error) {
		t := c.Now()
		out := pingOut{NowUTC: t.UTC().Format(time.RFC3339), NowIST: t.In(ist).Format(time.RFC3339)}
		return fmt.Sprintf("Kioku is reachable. %s UTC, %s IST", out.NowUTC, out.NowIST), out, nil
	})
	return s
}

func newServer(version string, c clock.Clock, l *slog.Logger) (*mcp.Server, *registry) {
	s := mcp.NewServer(&mcp.Implementation{Name: "kioku", Version: version},
		&mcp.ServerOptions{Instructions: instructions})
	reg := &registry{server: s, names: map[string]bool{}}
	s.AddReceivingMiddleware(logCalls(reg, c, l))
	return s, reg
}
