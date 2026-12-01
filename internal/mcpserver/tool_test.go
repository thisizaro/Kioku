package mcpserver

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thisizaro/kioku/internal/domain"
)

const marker = "himitsu-marker"

type probeIn struct {
	Word  string               `json:"word"`
	Count int                  `json:"count,omitempty"`
	Item  probeItem            `json:"item,omitzero"`
	Items []probeItem          `json:"items,omitempty"`
	ByKey map[string]probeItem `json:"by_key,omitempty"`
}

type probeItem struct {
	A string `json:"a,omitempty"`
}

func (in probeIn) Validate() error {
	if in.Word == "" {
		return &domain.KiokuError{Field: "word", Message: "must not be empty"}
	}
	return nil
}

// stepClock advances 5 ms on every reading.
type stepClock struct{ t time.Time }

func (c *stepClock) Now() time.Time {
	c.t = c.t.Add(5 * time.Millisecond)
	return c.t
}

var testSession = uuid.MustParse("0b7e1f52-8a53-4f0e-9d51-6f1a3c1f7a01")

type probeOut struct {
	OK bool `json:"ok"`
}

// call runs one tool with the given handler result and returns the reply and the log lines.
func call(t *testing.T, handlerErr error, name string, args any) (string, bool, []map[string]any, error) {
	t.Helper()
	var logs bytes.Buffer
	l := slog.New(slog.NewJSONHandler(&logs, nil))
	s, reg := newServer("test", &stepClock{}, l)
	addTool(reg, &mcp.Tool{Name: "probe", Description: "d"}, func(ctx context.Context, _ probeIn) (string, probeOut, error) {
		setSession(ctx, testSession)
		return "compact text", probeOut{OK: true}, handlerErr
	})
	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	if _, err := s.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	res, callErr := cs.CallTool(ctx, &mcp.CallToolParams{Name: name, Arguments: args})
	var lines []map[string]any
	for line := range strings.Lines(logs.String()) {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatal(err)
		}
		if m["msg"] == "tool_call" {
			lines = append(lines, m)
		}
	}
	if strings.Contains(logs.String(), marker) {
		t.Errorf("learner text in logs: %s", logs.String())
	}
	if callErr != nil {
		return "", true, lines, callErr
	}
	return res.Content[0].(*mcp.TextContent).Text, res.IsError, lines, nil
}

func TestToolCallIsLoggedOnce(t *testing.T) {
	text, isErr, lines, err := call(t, nil, "probe", probeIn{Word: marker})
	if err != nil || isErr || text != "compact text" {
		t.Fatalf("%q %v %v", text, isErr, err)
	}
	if len(lines) != 1 {
		t.Fatalf("lines %v", lines)
	}
	l := lines[0]
	if l["tool"] != "probe" || l["ok"] != true || l["session_id"] != testSession.String() || l["level"] != "INFO" || l["duration_ms"] != 5.0 {
		t.Errorf("line %v", l)
	}
}

func TestUnexpectedErrorIsHiddenFromTheClientAndLogged(t *testing.T) {
	text, isErr, lines, err := call(t, fmt.Errorf("look up %q: %w", marker, dbError{}), "probe", probeIn{Word: marker})
	if err != nil || !isErr || text != "internal error" {
		t.Errorf("%q %v %v", text, isErr, err)
	}
	if len(lines) != 1 || lines[0]["ok"] != false || lines[0]["level"] != "ERROR" || lines[0]["err"] != "*fmt.wrapError: mcpserver.dbError[22P02]" {
		t.Errorf("lines %v", lines)
	}
}

func TestKiokuErrorReachesTheClientButNotTheLog(t *testing.T) {
	e := fmt.Errorf("add: %w", &domain.KiokuError{Field: "word", Message: "cannot use " + marker})
	text, isErr, lines, err := call(t, e, "probe", probeIn{Word: "x"})
	if err != nil || !isErr || text != "word: cannot use "+marker {
		t.Errorf("%q %v %v", text, isErr, err)
	}
	if len(lines) != 1 || lines[0]["ok"] != false || lines[0]["level"] != "WARN" {
		t.Errorf("lines %v", lines)
	}
}

func TestSchemaFailureIsLoggedWithoutItsText(t *testing.T) {
	_, isErr, lines, _ := call(t, nil, "probe", map[string]any{"word": "x", "count": marker})
	if !isErr {
		t.Error("schema failure accepted")
	}
	if len(lines) != 1 || lines[0]["ok"] != false || lines[0]["tool"] != "probe" {
		t.Errorf("lines %v", lines)
	}
}

func TestUnknownToolNameIsNotLogged(t *testing.T) {
	_, isErr, lines, _ := call(t, nil, marker, map[string]any{})
	if !isErr {
		t.Error("unknown tool accepted")
	}
	if len(lines) != 1 || lines[0]["tool"] != "unknown" || lines[0]["ok"] != false {
		t.Errorf("lines %v", lines)
	}
}

func TestUnknownFieldsDoNotFailTheCall(t *testing.T) {
	text, isErr, _, err := call(t, nil, "probe", map[string]any{
		"word": "x", "mistakes": []string{marker}, "item": map[string]any{"zz": 1},
		"items": []any{map[string]any{"zz": 1}}, "by_key": map[string]any{"k": map[string]any{"zz": 1}},
	})
	if err != nil || isErr || text != "compact text" {
		t.Errorf("%q %v %v", text, isErr, err)
	}
}

// dbError looks like a Postgres error: its text quotes input, and it has a SQLSTATE.
type dbError struct{}

func (dbError) Error() string    { return "invalid input syntax: " + marker }
func (dbError) SQLState() string { return "22P02" }

func TestFailureJoinedToAKiokuErrorIsNotLost(t *testing.T) {
	e := errors.Join(&domain.KiokuError{Field: "word", Message: "bad"}, dbError{})
	text, isErr, lines, err := call(t, e, "probe", probeIn{Word: "x"})
	if err != nil || !isErr || text != "internal error" {
		t.Errorf("%q %v %v", text, isErr, err)
	}
	if len(lines) != 1 || lines[0]["level"] != "ERROR" || !strings.Contains(fmt.Sprint(lines[0]["err"]), "dbError[22P02]") {
		t.Errorf("lines %v", lines)
	}
}

func TestErrorDescriptionIsBounded(t *testing.T) {
	err := error(dbError{})
	for range 500 {
		err = fmt.Errorf("again: %w", err)
	}
	_, _, lines, _ := call(t, err, "probe", probeIn{Word: "x"})
	if len(lines) != 1 || len(fmt.Sprint(lines[0]["err"])) > 300 {
		t.Errorf("lines %v", lines)
	}
}

func TestValidateRunsBeforeTheHandler(t *testing.T) {
	text, isErr, lines, err := call(t, nil, "probe", probeIn{})
	if err != nil || !isErr || text != "word: must not be empty" {
		t.Errorf("%q %v %v", text, isErr, err)
	}
	if len(lines) != 1 || lines[0]["session_id"] != "" {
		t.Errorf("the handler ran: %v", lines)
	}
}

type badOut struct {
	V leakyJSON `json:"v"`
}

type leakyJSON struct{}

func (leakyJSON) MarshalJSON() ([]byte, error) { return nil, errors.New("host=10.0.0.1 " + marker) }

func TestFailuresAfterTheHandlerStayInternal(t *testing.T) {
	var logs bytes.Buffer
	s, reg := newServer("test", &stepClock{}, slog.New(slog.NewJSONHandler(&logs, nil)))
	addTool(reg, &mcp.Tool{Name: "probe", Description: "d"}, func(context.Context, probeIn) (string, badOut, error) {
		return "x", badOut{}, nil
	})
	_, err := connect(t, s).CallTool(context.Background(), &mcp.CallToolParams{Name: "probe", Arguments: probeIn{Word: "x"}})
	if err == nil || !strings.Contains(err.Error(), "internal error") || strings.Contains(err.Error(), marker) {
		t.Errorf("client got %v", err)
	}
	if strings.Contains(logs.String(), marker) || !strings.Contains(logs.String(), `"level":"ERROR"`) {
		t.Errorf("logs %s", logs.String())
	}
}

func connect(t *testing.T, s *mcp.Server) *mcp.ClientSession {
	t.Helper()
	ctx := context.Background()
	ct, st := mcp.NewInMemoryTransports()
	if _, err := s.Connect(ctx, st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx, ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs
}

func TestPanicLogLine(t *testing.T) {
	for _, method := range []string{"tools/call", "ping"} {
		var logs bytes.Buffer
		_, reg := newServer("test", &stepClock{}, slog.New(slog.DiscardHandler))
		reg.names["probe"] = true
		h := logCalls(reg, &stepClock{}, slog.New(slog.NewJSONHandler(&logs, nil)))(
			func(context.Context, string, mcp.Request) (mcp.Result, error) { panic(marker) })
		var req mcp.Request = &mcp.ServerRequest[*mcp.PingParams]{Params: &mcp.PingParams{}}
		if method == "tools/call" {
			req = &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "probe"}}
		}
		if _, err := h(context.Background(), method, req); err == nil || err.Error() != "internal error" {
			t.Errorf("%s: err %v", method, err)
		}
		if strings.Count(logs.String(), "\n") != 1 || strings.Contains(logs.String(), marker) {
			t.Errorf("%s: logs %s", method, logs.String())
		}
		for _, want := range []string{`"level":"ERROR"`, `"panic":"string"`, "tool_test.go"} {
			if !strings.Contains(logs.String(), want) {
				t.Errorf("%s: no %s in %s", method, want, logs.String())
			}
		}
		if method == "tools/call" && !strings.Contains(logs.String(), `"tool":"probe"`) {
			t.Errorf("logs %s", logs.String())
		}
	}
}

type backwards struct{ t time.Time }

func (c *backwards) Now() time.Time {
	c.t = c.t.Add(-time.Hour)
	return c.t
}

func TestDurationIsNeverNegative(t *testing.T) {
	var logs bytes.Buffer
	_, reg := newServer("test", &backwards{}, slog.New(slog.DiscardHandler))
	h := logCalls(reg, &backwards{}, slog.New(slog.NewJSONHandler(&logs, nil)))(
		func(context.Context, string, mcp.Request) (mcp.Result, error) { return &mcp.CallToolResult{}, nil })
	_, _ = h(context.Background(), "tools/call", &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "x"}})
	if !strings.Contains(logs.String(), `"duration_ms":0`) {
		t.Errorf("logs %s", logs.String())
	}
}

func TestOnlyInvalidParamsErrorsReachTheClient(t *testing.T) {
	for code, want := range map[int64]string{
		jsonrpc.CodeInvalidParams: "bad argument", jsonrpc.CodeInternalError: "internal error",
	} {
		_, reg := newServer("test", &stepClock{}, slog.New(slog.DiscardHandler))
		h := logCalls(reg, &stepClock{}, slog.New(slog.DiscardHandler))(
			func(context.Context, string, mcp.Request) (mcp.Result, error) {
				return nil, &jsonrpc.Error{Code: code, Message: "bad argument"}
			})
		_, err := h(context.Background(), "tools/call", &mcp.CallToolRequest{Params: &mcp.CallToolParamsRaw{Name: "x"}})
		if err == nil || err.Error() != want {
			t.Errorf("code %d: %v", code, err)
		}
	}
}
