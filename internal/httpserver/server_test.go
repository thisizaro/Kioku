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
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thisizaro/kioku/internal/auth"
	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/logging"
	"github.com/thisizaro/kioku/internal/mcpserver"
)

const token = "test-token-0123456789-0123456789-abcdef"

var learner = uuid.MustParse("6b4f8a0e-3c55-4d7e-9a8b-0c1d2e3f4a5b")

// tokens is a fake resolver: one known token per user.
type tokens map[string]uuid.UUID

func (m tokens) Resolve(_ context.Context, tok string) (uuid.UUID, error) {
	if id, ok := m[tok]; ok {
		return id, nil
	}
	return uuid.UUID{}, auth.ErrUnauthorized
}

func handler(tok string, logs io.Writer) http.Handler {
	var resolver Resolver
	if tok != "" {
		resolver = tokens{tok: learner}
	}
	return New(Options{
		AllowedHosts: []string{"localhost", "127.0.0.1"},
		Tokens:       resolver,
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

const toolCall = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ping","arguments":{}}}`

func TestBearerHeader(t *testing.T) {
	h := handler(token, io.Discard)
	for _, c := range []struct {
		path, header string
		want         int
	}{
		{"/mcp", "Bearer " + token, 200},
		{"/mcp", "bearer " + token, 200},
		{"/mcp", "Bearer wrong", 401},
		{"/mcp", "Basic " + token, 401},
		{"/mcp", "", 401},
		{"/mcp/u/" + token, "Bearer wrong", 200},
	} {
		r := httptest.NewRequestWithContext(context.Background(), "POST", c.path, strings.NewReader(toolCall))
		r.Host = "localhost"
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("Accept", "application/json, text/event-stream")
		if c.header != "" {
			r.Header.Set("Authorization", c.header)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != c.want {
			t.Errorf("%s %q: %d %s", c.path, c.header, w.Code, w.Body)
		}
	}
}

func TestToolCallLogNamesTheUser(t *testing.T) {
	var logs bytes.Buffer
	request(handler(token, &logs), "POST", "localhost", "/mcp/u/"+token, toolCall)
	if !strings.Contains(logs.String(), `"user_id":"`+learner.String()+`"`) {
		t.Errorf("logs %s", logs.String())
	}
}

func TestBatchesAreRefused(t *testing.T) {
	w := request(handler(token, io.Discard), "POST", "localhost", "/mcp/u/"+token, " \n["+toolCall+","+toolCall+"]")
	if w.Code != 400 {
		t.Errorf("%d %s", w.Code, w.Body)
	}
}

func TestRateLimitCountsToolCallsPerUser(t *testing.T) {
	other := uuid.New()
	now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	h := New(Options{
		AllowedHosts: []string{"localhost"}, Tokens: tokens{token: learner, "other": other}, RateLimitPerMin: 3,
		MCP: mcpserver.New("t", clock.Real{}, slog.New(slog.DiscardHandler)), Logger: slog.New(slog.DiscardHandler),
		Clock: movable{&now},
	})
	list := `{"jsonrpc":"2.0","id":1,"method":"tools/list"}`
	for i, c := range []struct {
		tok, body string
		want      int
	}{
		{token, toolCall, 200}, {token, toolCall, 200}, {token, toolCall, 200}, {token, list, 200},
		{token, toolCall, 429}, {"other", toolCall, 200},
	} {
		if w := request(h, "POST", "localhost", "/mcp/u/"+c.tok, c.body); w.Code != c.want {
			t.Errorf("request %d: %d %s", i, w.Code, w.Body)
		}
	}
	now = now.Add(20 * time.Second) // 3 per minute: one call back every 20 seconds
	if w := request(h, "POST", "localhost", "/mcp/u/"+token, toolCall); w.Code != 200 {
		t.Errorf("after the wait: %d", w.Code)
	}
	if w := request(h, "POST", "localhost", "/mcp/u/"+token, toolCall); w.Code != 429 {
		t.Errorf("no second call yet: %d", w.Code)
	}
}

type movable struct{ t *time.Time }

func (m movable) Now() time.Time { return *m.t }

func TestRateLimitCannotBeDodged(t *testing.T) {
	now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	h := New(Options{
		AllowedHosts: []string{"localhost"}, Tokens: tokens{token: learner}, RateLimitPerMin: 2,
		MCP: mcpserver.New("t", clock.Real{}, slog.New(slog.DiscardHandler)), Logger: slog.New(slog.DiscardHandler),
		Clock: movable{&now},
	})
	sneaky := `{"jsonrpc":"2.0","id":1,"method":"tools/call","Method":"x","params":{"name":"ping","arguments":{}}}`
	codes := []int{}
	for range 4 {
		codes = append(codes, request(h, "POST", "localhost", "/mcp/u/"+token, sneaky).Code)
	}
	if !slices.Contains(codes, 429) {
		t.Errorf("never limited: %v", codes)
	}
}

func TestUndecodableBodyIsRefused(t *testing.T) {
	for _, body := range []string{"{", `"text"`, `{"jsonrpc":"2.0","id":1,"method":7}`} {
		if w := request(handler(token, io.Discard), "POST", "localhost", "/mcp/u/"+token, body); w.Code != 400 {
			t.Errorf("%q: %d", body, w.Code)
		}
	}
}

func TestReadyzPingsOneAtATimeAndCaches(t *testing.T) {
	now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	var mu sync.Mutex
	running, most, pings := 0, 0, 0
	release := make(chan struct{})
	ready := func(context.Context) error {
		mu.Lock()
		running++
		pings++
		most = max(most, running)
		mu.Unlock()
		<-release
		mu.Lock()
		running--
		mu.Unlock()
		return nil
	}
	h := New(Options{AllowedHosts: []string{"localhost"}, Ready: ready, Clock: movable{&now},
		MCP: mcpserver.New("t", clock.Real{}, slog.New(slog.DiscardHandler)), Logger: slog.New(slog.DiscardHandler)})
	var wg sync.WaitGroup
	codes := make(chan int, 10)
	for range 10 {
		wg.Go(func() { codes <- request(h, "GET", "localhost", "/readyz", "").Code })
	}
	time.Sleep(100 * time.Millisecond)
	close(release)
	wg.Wait()
	close(codes)
	if most != 1 {
		t.Errorf("%d pings ran at once", most)
	}
	before := pings
	if w := request(h, "GET", "localhost", "/readyz", ""); w.Code != 200 || pings != before {
		t.Errorf("cached result: %d, %d pings", w.Code, pings-before)
	}
	now = now.Add(6 * time.Second)
	request(h, "GET", "localhost", "/readyz", "")
	if pings != before+1 {
		t.Errorf("stale result not refreshed: %d pings", pings)
	}
}

// slow counts lookups and refuses every token.
type slow struct {
	mu    sync.Mutex
	calls int
}

func (s *slow) Resolve(context.Context, string) (uuid.UUID, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.calls++
	return uuid.UUID{}, auth.ErrUnauthorized
}

func TestTokenLookupsAreLimitedBeforeTheDatabase(t *testing.T) {
	now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	res := &slow{}
	h := New(Options{AllowedHosts: []string{"localhost"}, Tokens: res, LookupsPerSecond: 5,
		MCP: mcpserver.New("t", clock.Real{}, slog.New(slog.DiscardHandler)), Logger: slog.New(slog.DiscardHandler), Clock: movable{&now}})
	codes := map[int]int{}
	for range 30 {
		codes[request(h, "POST", "localhost", "/mcp/u/"+strings.Repeat("a", 43), toolCall).Code]++
	}
	if res.calls > 10 || codes[429] < 20 {
		t.Errorf("%d lookups reached the store, codes %v", res.calls, codes)
	}
}

func TestReadinessDoesNotCacheACancelledCheck(t *testing.T) {
	now := time.Date(2026, 12, 8, 18, 0, 0, 0, time.UTC)
	calls := 0
	h := New(Options{AllowedHosts: []string{"localhost"}, Clock: movable{&now}, Logger: slog.New(slog.DiscardHandler),
		MCP:   mcpserver.New("t", clock.Real{}, slog.New(slog.DiscardHandler)),
		Ready: func(ctx context.Context) error { calls++; return ctx.Err() }})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequestWithContext(ctx, "GET", "/readyz", nil)
	r.Host = "localhost"
	h.ServeHTTP(httptest.NewRecorder(), r)
	if w := request(h, "GET", "localhost", "/readyz", ""); w.Code != 200 || calls != 2 {
		t.Errorf("a cancelled check was cached: %d after %d checks", w.Code, calls)
	}
}

func TestDashboardIsMountedUnderApp(t *testing.T) {
	var logs bytes.Buffer
	// Like the real dashboard, it routes with a ServeMux of its own, which overwrites r.Pattern.
	// A path it does not know is answered by the mux's own 404.
	dash := http.NewServeMux()
	for _, p := range []string{"GET /app", "GET /app/words", "GET /app/static/"} {
		dash.HandleFunc(p, func(w http.ResponseWriter, r *http.Request) { _, _ = io.WriteString(w, "dashboard "+r.URL.Path) })
	}
	h := New(Options{AllowedHosts: []string{"localhost"}, Logger: logging.New(&logs, slog.LevelInfo), Clock: clock.Real{}, Dashboard: dash,
		MCP: mcpserver.New("test", clock.Real{}, logging.New(io.Discard, slog.LevelInfo))})
	for _, path := range []string{"/app", "/app/words", "/app/static/style.css"} {
		logs.Reset()
		w := request(h, "GET", "localhost", path, "")
		if w.Code != http.StatusOK || w.Body.String() != "dashboard "+path || !strings.Contains(logs.String(), `"route":"dashboard"`) {
			t.Errorf("%s: %d %q %s", path, w.Code, w.Body.String(), logs.String())
		}
	}
	logs.Reset()
	if w := request(h, "GET", "localhost", "/app/nothing-here", ""); w.Code != http.StatusNotFound || !strings.Contains(logs.String(), `"route":"dashboard"`) {
		t.Errorf("unknown dashboard page: %d %s", w.Code, logs.String())
	}
	if w := request(h, "GET", "evil.example", "/app", ""); w.Code == http.StatusOK {
		t.Error("the host check does not cover the dashboard")
	}
	if w := request(handler(token, io.Discard), "GET", "localhost", "/app", ""); w.Code != http.StatusNotFound {
		t.Errorf("without a dashboard: %d", w.Code)
	}
}
