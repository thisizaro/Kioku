// Package mcpserver defines Kioku's MCP tools and the instructions sent to Claude.
package mcpserver

import (
	"context"
	_ "embed"
	"fmt"
	"log/slog"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thisizaro/kioku/internal/app"
	"github.com/thisizaro/kioku/internal/clock"
)

// instructions is the teaching protocol Claude receives with the connector (ARCHITECTURE 10).
// It is plain text in a file so it can be tuned and reviewed like code.
//
//go:embed instructions.md
var instructions string

var ist = time.FixedZone("IST", 5*60*60+30*60)

type pingIn struct{}

func (pingIn) Validate() error { return nil }

type pingOut struct {
	NowUTC string `json:"now_utc"`
	NowIST string `json:"now_ist"`
}

// New returns the MCP server with every tool.
func New(version string, c clock.Clock, l *slog.Logger, opts ...Option) *mcp.Server {
	s, reg := newServer(version, c, l, opts...)
	addTool(reg, &mcp.Tool{
		Name:        "ping",
		Title:       "Check the connection",
		Description: "Returns the server time in UTC and IST.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: nonDestructive(), OpenWorldHint: nonDestructive()},
	}, func(context.Context, pingIn) (string, pingOut, error) {
		t := c.Now()
		out := pingOut{NowUTC: t.UTC().Format(time.RFC3339), NowIST: t.In(ist).Format(time.RFC3339)}
		return fmt.Sprintf("Kioku is reachable. %s UTC, %s IST", out.NowUTC, out.NowIST), out, nil
	})
	return s
}

// Option adjusts the server.
type Option func(*registry)

// WithLessons adds the lesson tools.
func WithLessons(l *app.Lessons) Option { return func(r *registry) { r.lessons = l } }

// WithDeadline limits how long one tool call may run. The SDK does not pass on the HTTP
// request's deadline, so it is set here.
func WithDeadline(d time.Duration) Option { return func(r *registry) { r.deadline = d } }

func newServer(version string, c clock.Clock, l *slog.Logger, opts ...Option) (*mcp.Server, *registry) {
	s := mcp.NewServer(&mcp.Implementation{Name: "kioku", Version: version},
		&mcp.ServerOptions{Instructions: instructions})
	reg := &registry{server: s, names: map[string]bool{}, deadline: 25 * time.Second}
	for _, o := range opts {
		o(reg)
	}
	if reg.lessons != nil {
		addLessonTools(reg, reg.lessons)
	}
	s.AddReceivingMiddleware(logCalls(reg, c, l))
	return s, reg
}
