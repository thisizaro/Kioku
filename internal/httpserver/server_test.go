package httpserver

import (
	"bytes"
	"context"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thisizaro/kioku/internal/logging"
	"github.com/thisizaro/kioku/internal/mcpserver"
)

const token = "test-token-0123456789-0123456789-abcdef"

func handler(tok string, logs io.Writer) http.Handler {
	return New(Options{
		AllowedHosts: []string{"localhost", "127.0.0.1"},
		SpikeToken:   tok,
		MCP:          mcpserver.New("test", time.Now),
		Logger:       logging.New(logs, slog.LevelDebug),
	})
}

func request(h http.Handler, method, host, path, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(context.Background(), method, path, strings.NewReader(body))
	r.Host = host
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json, text/event-stream")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w
}

func TestHealthz(t *testing.T) {
	w := request(handler(token, io.Discard), "GET", "localhost:8080", "/healthz", "")
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"ok":true}` {
		t.Fatalf("%d %q", w.Code, w.Body)
	}
}

func TestHostCheck(t *testing.T) {
	for host, want := range map[string]int{
		"localhost": 200, "LOCALHOST:9999": 200, "127.0.0.1:80": 200,
		"evil.example": 403, "localhost.evil.example": 403, "": 403,
	} {
		if got := request(handler(token, io.Discard), "GET", host, "/healthz", "").Code; got != want {
			t.Errorf("host %q: got %d want %d", host, got, want)
		}
	}
}

func TestTokenRejection(t *testing.T) {
	cases := []struct{ configured, sent string }{{token, "wrong"}, {token, token + "x"}, {"", "anything"}}
	for _, c := range cases {
		w := request(handler(c.configured, io.Discard), "POST", "localhost", "/mcp/u/"+c.sent, "{}")
		if w.Code != 401 || strings.TrimSpace(w.Body.String()) != `{"error":"unauthorized"}` {
			t.Errorf("%+v: %d %q", c, w.Code, w.Body)
		}
	}
	if got := request(handler("", io.Discard), "POST", "localhost", "/mcp/u/", "{}").Code; got == 200 {
		t.Error("empty token accepted")
	}
}

func TestUnsetTokenMatchesNothing(t *testing.T) {
	for _, got := range []string{"", "anything"} {
		if tokenMatches("", got) {
			t.Errorf("unset token matched %q", got)
		}
	}
	if !tokenMatches(token, token) {
		t.Error("the configured token was refused")
	}
}

func TestBodyLimit(t *testing.T) {
	body := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"` + strings.Repeat("a", 256<<10) + `"}}`
	if w := request(handler(token, io.Discard), "POST", "localhost", "/mcp/u/"+token, body); w.Code != 413 {
		t.Fatalf("got %d %q", w.Code, w.Body)
	}
}

func TestLogsNeverContainToken(t *testing.T) {
	var logs bytes.Buffer
	request(handler(token, &logs), "POST", "localhost", "/mcp/u/"+token, "{}")
	if logs.Len() == 0 {
		t.Fatal("request was not logged")
	}
	if strings.Contains(logs.String(), token) {
		t.Errorf("token in logs: %s", logs.String())
	}
}

func TestMCPClientEndToEnd(t *testing.T) {
	srv := httptest.NewServer(handler(token, io.Discard))
	defer srv.Close()
	ctx := context.Background()
	client := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil)
	s, err := client.Connect(ctx, &mcp.StreamableClientTransport{
		Endpoint: srv.URL + "/mcp/u/" + token, DisableStandaloneSSE: true,
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if s.InitializeResult().Instructions == "" {
		t.Error("no instructions")
	}
	tools, err := s.ListTools(ctx, nil)
	if err != nil || len(tools.Tools) != 1 || tools.Tools[0].Name != "ping" {
		t.Fatalf("tools %+v err %v", tools, err)
	}
	res, err := s.CallTool(ctx, &mcp.CallToolParams{Name: "ping"})
	if err != nil || res.IsError {
		t.Fatalf("res %+v err %v", res, err)
	}
	out, _ := res.StructuredContent.(map[string]any)
	utcText, _ := out["now_utc"].(string)
	istText, _ := out["now_ist"].(string)
	utc, err1 := time.Parse(time.RFC3339, utcText)
	ist, err2 := time.Parse(time.RFC3339, istText)
	if err1 != nil || err2 != nil || !utc.Equal(ist) {
		t.Fatalf("times %v", out)
	}
	if _, off := ist.Zone(); off != 19800 {
		t.Errorf("IST offset %d", off)
	}
}

func TestShutdownLetsInFlightRequestFinish(t *testing.T) {
	started := make(chan struct{})
	release := make(chan struct{})
	h := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		close(started)
		<-release
		_, _ = io.WriteString(w, "done")
	})
	ln, err := (&net.ListenConfig{}).Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, ln, h, 5*time.Second) }()
	body := make(chan string, 1)
	go func() {
		req, _ := http.NewRequestWithContext(context.Background(), "GET", "http://"+ln.Addr().String(), nil)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			body <- err.Error()
			return
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		body <- string(b)
	}()
	<-started
	cancel()
	// Wait until new connections are refused, so the server is really stopping.
	for {
		c, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", ln.Addr().String())
		if err != nil {
			break
		}
		_ = c.Close()
	}
	// An abrupt close would end the request now, before its handler may reply.
	select {
	case got := <-body:
		t.Fatalf("request ended early with %q", got)
	case <-time.After(200 * time.Millisecond):
	}
	close(release)
	if got := <-body; got != "done" {
		t.Errorf("in-flight request got %q", got)
	}
	if err := <-served; err != nil {
		t.Errorf("Serve returned %v", err)
	}
}
