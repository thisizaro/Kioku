package mcpserver

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thisizaro/kioku/internal/app"
	"github.com/thisizaro/kioku/internal/auth"
	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/logging"
)

// registry is the server plus the tool names it knows, the only names that may be logged.
type registry struct {
	server   *mcp.Server
	names    map[string]bool
	deadline time.Duration
	lessons  *app.Lessons
}

// callRecord collects what the tool_call log line needs. Handlers fill it through the context.
type callRecord struct {
	sessionID string
	failure   string // types of an unexpected error, see describe
}

type recordKey struct{}

// setSession notes the lesson session a call worked on. Call it only once the session is
// known to belong to the user: the type keeps client text out of the log.
func setSession(ctx context.Context, id uuid.UUID) {
	if r, ok := ctx.Value(recordKey{}).(*callRecord); ok {
		r.sessionID = id.String()
	}
}

// handler returns the compact text Claude reads and the structured output.
type handler[In, Out any] func(ctx context.Context, in In) (string, Out, error)

// input is a tool input that can check its own limits.
type input interface{ Validate() error }

// addTool registers a tool. The input's Validate runs before the handler. A KiokuError goes to the client as it is; any other error is
// logged and reaches the client only as "internal error".
func addTool[In input, Out any](r *registry, t *mcp.Tool, h handler[In, Out]) {
	schema, err := jsonschema.For[In](nil)
	if err != nil {
		panic(fmt.Sprintf("input schema of %s: %v", t.Name, err)) // a programming error, found by any test
	}
	allowUnknownFields(schema)
	t.InputSchema = schema
	r.names[t.Name] = true
	mcp.AddTool(r.server, t, func(ctx context.Context, _ *mcp.CallToolRequest, in In) (*mcp.CallToolResult, Out, error) {
		var text string
		var out Out
		err := in.Validate()
		if err == nil {
			text, out, err = h(ctx, in)
		}
		if err != nil {
			var zero Out
			if known := asKiokuError(err); known != nil {
				return nil, zero, known
			}
			if rec, ok := ctx.Value(recordKey{}).(*callRecord); ok {
				rec.failure = describe(err)
			}
			return nil, zero, errInternal
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: text}}}, out, nil
	})
}

var errInternal = errors.New("internal error")

// asKiokuError finds a KiokuError along a chain of single wraps. It does not look inside
// errors.Join, where a real failure may stand next to it.
func asKiokuError(err error) *domain.KiokuError {
	for err != nil {
		if known, ok := err.(*domain.KiokuError); ok { //nolint:errorlint // walks the chain by hand, see DEC-0031
			return known
		}
		err = errors.Unwrap(err)
	}
	return nil
}

// describe names the types in an error chain, with the SQLSTATE of database errors. It
// never uses Error(), whose text can quote the learner.
func describe(err error) string {
	var parts []string
	var walk func(error)
	walk = func(e error) {
		if e == nil || len(parts) == 8 {
			return
		}
		part := fmt.Sprintf("%T", e)
		if s, ok := e.(interface{ SQLState() string }); ok { //nolint:errorlint // each link is inspected in turn, see DEC-0031
			part += "[" + s.SQLState() + "]"
		}
		parts = append(parts, part[:min(len(part), 80)])
		switch u := e.(type) { //nolint:errorlint // each link is inspected in turn, see DEC-0031
		case interface{ Unwrap() error }:
			walk(u.Unwrap())
		case interface{ Unwrap() []error }:
			for _, inner := range u.Unwrap() {
				walk(inner)
			}
		}
	}
	walk(err)
	out := strings.Join(parts, ": ")
	return out[:min(len(out), 300)]
}

// allowUnknownFields lets a newer or over-eager client send extra fields: losing a whole
// lesson because of one is worse than ignoring it.
func allowUnknownFields(s *jsonschema.Schema) {
	if s == nil {
		return
	}
	if a := s.AdditionalProperties; a != nil && a.Not != nil {
		s.AdditionalProperties = nil
	}
	allowUnknownFields(s.AdditionalProperties) // the element type of a map
	for _, p := range s.Properties {
		allowUnknownFields(p)
	}
	allowUnknownFields(s.Items)
}

// logCalls writes one tool_call line per call. It logs no arguments, results or error text,
// all of which can quote the learner. It also recovers
// panics: the SDK runs handlers on their own goroutines, where HTTP middleware cannot.
func logCalls(r *registry, c clock.Clock, l *slog.Logger) mcp.Middleware {
	return func(next mcp.MethodHandler) mcp.MethodHandler {
		return func(ctx context.Context, method string, req mcp.Request) (res mcp.Result, err error) {
			rec := &callRecord{}
			start := c.Now()
			defer func() {
				level := slog.LevelInfo
				var attrs []any
				if v := recover(); v != nil {
					level = slog.LevelError
					attrs = append(attrs, "panic", fmt.Sprintf("%T", v), "stack", logging.PanicStack())
					res, err = nil, errInternal
				}
				call, isCall := req.(*mcp.CallToolRequest)
				if !isCall {
					if level == slog.LevelError {
						l.Log(ctx, level, "mcp panic", attrs...)
					}
					return
				}
				// Only invalid-params errors describe the client's own mistake. Anything else
				// arose after the handler returned, such as while encoding its output.
				var wire *jsonrpc.Error
				if err != nil && !errors.Is(err, errInternal) && (!errors.As(err, &wire) || wire.Code != jsonrpc.CodeInvalidParams) {
					rec.failure = describe(err)
					err = errInternal
				}
				name := "unknown"
				if r.names[call.Params.Name] {
					name = call.Params.Name
				}
				result, _ := res.(*mcp.CallToolResult)
				ok := err == nil && result != nil && !result.IsError
				if !ok && level == slog.LevelInfo {
					level = slog.LevelWarn
				}
				if rec.failure != "" {
					level = slog.LevelError
					attrs = append(attrs, "err", rec.failure)
				}
				user := ""
				if id, ok := auth.UserID(ctx); ok {
					user = id.String()
				}
				attrs = append(attrs, "tool", name, "user_id", user, "session_id", rec.sessionID, "ok", ok,
					"duration_ms", clock.Millis(c, start))
				l.Log(ctx, level, "tool_call", attrs...)
			}()
			ctx = context.WithValue(ctx, recordKey{}, rec)
			if _, isCall := req.(*mcp.CallToolRequest); isCall {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, r.deadline)
				defer cancel()
			}
			return next(ctx, method, req)
		}
	}
}
