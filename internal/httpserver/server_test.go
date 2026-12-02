package httpserver

import (
	"bytes"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/logging"
	"github.com/thisizaro/kioku/internal/mcpserver"
)

const token = "test-token-0123456789-0123456789-abcdef"

func handler(tok string, logs io.Writer) http.Handler {
	return New(Options{
		AllowedHosts: []string{"localhost", "127.0.0.1"},
		SpikeToken:   tok,
		MCP:          mcpserver.New("test", clock.Real{}, logging.New(logs, slog.LevelDebug)),
		Logger:       logging.New(logs, slog.LevelDebug),
		Clock:        clock.Real{},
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
	ctx, cancel := context.WithCancel(context.Background())
	url, served := serveOn(t, ctx, h, 5*time.Second, io.Discard)
	body := make(chan string, 1)
	go func() {
		req, _ := http.NewRequestWithContext(context.Background(), "GET", url, nil)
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
		c, err := (&net.Dialer{}).DialContext(context.Background(), "tcp", strings.TrimPrefix(url, "http://"))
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

func TestNearMissPathsNeverLogTheToken(t *testing.T) {
	for _, path := range []string{
		"/mcp/u//" + token, "/mcp//u/" + token, "/mcp/u/./" + token, "/MCP/u/" + token, "/mcp/" + token,
		"/mcp/u/x/" + token, "/mcp/u%2F%2F" + token, "/mcp/u/%20" + token, "/mcp/u/%22" + token, "/" + token,
		"/healthz/" + token,
	} {
		var logs bytes.Buffer
		request(handler(token, &logs), "POST", "localhost", path, "{}")
		if logs.Len() == 0 {
			t.Errorf("%s: request was not logged", path)
		}
		if strings.Contains(logs.String(), token) {
			t.Errorf("%s: token in logs: %s", path, logs.String())
		}
	}
}

func TestRequestLogNamesTheRoute(t *testing.T) {
	for path, want := range map[string]string{
		"/healthz": `"route":"healthz"`, "/mcp/u/wrong": `"route":"mcp"`, "/nope": `"route":"unmatched"`,
	} {
		var logs bytes.Buffer
		request(handler(token, &logs), "GET", "localhost", path, "")
		if !strings.Contains(logs.String(), want) {
			t.Errorf("%s: want %s in %s", path, want, logs.String())
		}
	}
}

func TestHTTPPanicBecomes500AndIsLogged(t *testing.T) {
	var logs bytes.Buffer
	h := logRequests(logging.New(&logs, slog.LevelInfo), clock.Real{}, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("learner text")
	}))
	w := request(h, "GET", "localhost", "/healthz", "")
	if w.Code != 500 || strings.Contains(w.Body.String(), "learner text") {
		t.Errorf("response %d %q", w.Code, w.Body)
	}
	if !strings.Contains(logs.String(), `"status":500`) || !strings.Contains(logs.String(), `"severity":"ERROR"`) {
		t.Errorf("logs: %s", logs.String())
	}
	if strings.Contains(logs.String(), "learner text") {
		t.Error("panic value reached the logs")
	}
}

func TestPingNeedsNoSessionOnAFreshInstance(t *testing.T) {
	const call = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ping","arguments":{}}}`
	for range 2 { // a new handler each time, and no initialize call
		w := request(handler(token, io.Discard), "POST", "localhost", "/mcp/u/"+token, call)
		if w.Code != 200 || w.Header().Get("Mcp-Session-Id") != "" ||
			!strings.HasPrefix(w.Header().Get("Content-Type"), "application/json") ||
			!strings.Contains(w.Body.String(), "now_utc") {
			t.Errorf("%d %v %s", w.Code, w.Header(), w.Body)
		}
	}
}

func TestBodyLimitBoundary(t *testing.T) {
	pre, post := `{"jsonrpc":"2.0","id":1,"method":"ping","params":{"x":"`, `"}}`
	for n, want := range map[int]int{256 << 10: 200, 256<<10 + 1: 413} {
		b := pre + strings.Repeat("a", n-len(pre)-len(post)) + post
		if w := request(handler(token, io.Discard), "POST", "localhost", "/mcp/u/"+token, b); w.Code != want {
			t.Errorf("%d bytes: %d, want %d", n, w.Code, want)
		}
	}
}

func TestRejectedHostIsExplainedInTheLog(t *testing.T) {
	var logs bytes.Buffer
	request(handler(token, &logs), "POST", "evil.example", "/mcp/u/"+token, "{}")
	if !strings.Contains(logs.String(), `"host rejected"`) || !strings.Contains(logs.String(), "evil.example") {
		t.Errorf("logs: %s", logs.String())
	}
	if strings.Contains(logs.String(), token) {
		t.Error("token in logs")
	}
}

type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func serveOn(t *testing.T, ctx context.Context, h http.Handler, d time.Duration, w io.Writer) (string, chan error) {
	t.Helper()
	ln, err := (&net.ListenConfig{}).Listen(ctx, "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- Serve(ctx, ln, h, d, logging.New(w, slog.LevelInfo)) }()
	return "http://" + ln.Addr().String(), served
}

func TestStopTimeoutCancelsTheHandlerAndReportsIt(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	started, ended := make(chan struct{}), make(chan struct{})
	url, served := serveOn(t, ctx, http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		close(started)
		<-r.Context().Done()
		close(ended)
	}), 50*time.Millisecond, io.Discard)
	go func() {
		req, _ := http.NewRequestWithContext(context.Background(), "GET", url, nil)
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
		}
	}()
	<-started
	cancel()
	if err := <-served; !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("err = %v", err)
	}
	select {
	case <-ended:
	case <-time.After(2 * time.Second):
		t.Error("handler still running after Serve returned")
	}
}

func TestServerErrorsGoThroughTheRedactingLogger(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	var logs lockedBuffer
	url, served := serveOn(t, ctx, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("boom /mcp/u/" + token)
	}), time.Second, &logs)
	req, _ := http.NewRequestWithContext(ctx, "GET", url, nil)
	if resp, err := http.DefaultClient.Do(req); err == nil {
		_ = resp.Body.Close()
	}
	cancel()
	if err := <-served; err != nil {
		t.Error(err)
	}
	if !strings.Contains(logs.String(), "/mcp/u/[redacted]") || strings.Contains(logs.String(), token) {
		t.Errorf("logs: %s", logs.String())
	}
}

type stepClock struct{ t time.Time }

func (c *stepClock) Now() time.Time {
	c.t = c.t.Add(7 * time.Millisecond)
	return c.t
}

func TestRequestDurationComesFromTheClock(t *testing.T) {
	var logs bytes.Buffer
	h := logRequests(logging.New(&logs, slog.LevelInfo), &stepClock{}, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	request(h, "GET", "localhost", "/healthz", "")
	if !strings.Contains(logs.String(), `"duration_ms":7`) {
		t.Errorf("logs %s", logs.String())
	}
}

func TestReadyz(t *testing.T) {
	never := func(ctx context.Context) error { <-ctx.Done(); return ctx.Err() }
	for name, c := range map[string]struct {
		ready func(context.Context) error
		code  int
	}{
		"ready":       {func(context.Context) error { return nil }, 200},
		"failing":     {func(context.Context) error { return errors.New("password=" + token) }, 503},
		"hanging":     {never, 503},
		"no database": {nil, 503},
	} {
		t.Run(name, func(t *testing.T) {
			var logs bytes.Buffer
			h := New(Options{AllowedHosts: []string{"localhost"}, Ready: c.ready, ReadyTimeout: 30 * time.Millisecond,
				MCP: mcpserver.New("t", clock.Real{}, slog.New(slog.DiscardHandler)), Logger: logging.New(&logs, slog.LevelInfo), Clock: clock.Real{}})
			w := request(h, "GET", "localhost", "/readyz", "")
			if w.Code != c.code || strings.Contains(w.Body.String()+logs.String(), token) {
				t.Errorf("%d %q %s", w.Code, w.Body, logs.String())
			}
			if !strings.Contains(logs.String(), `"route":"readyz"`) {
				t.Errorf("logs %s", logs.String())
			}
		})
	}
}

func TestReadyzDefaultTimeout(t *testing.T) {
	var left time.Duration
	l := slog.New(slog.DiscardHandler)
	h := New(Options{AllowedHosts: []string{"localhost"}, Logger: l, Clock: clock.Real{}, MCP: mcpserver.New("t", clock.Real{}, l),
		Ready: func(ctx context.Context) error { d, _ := ctx.Deadline(); left = time.Until(d); return nil }})
	request(h, "GET", "localhost", "/readyz", "")
	if left <= time.Second || left > 2*time.Second {
		t.Errorf("deadline in %v, want 2s", left)
	}
}
