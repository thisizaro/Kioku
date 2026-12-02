// Package httpserver wires the HTTP routes and their protections, and runs the server.
package httpserver

import (
	"bytes"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
	"golang.org/x/time/rate"

	"github.com/thisizaro/kioku/internal/auth"
	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/logging"
)

const (
	maxBodyBytes = 256 << 10
	routeHealth  = "GET /healthz"
	routeReady   = "GET /readyz"
	routeMCP     = "/mcp/u/{token}"
	routeBearer  = "/mcp"
	routeApp     = "/app"
	routeAppTree = "/app/"
)

// Options are the dependencies of the HTTP handler.
type Options struct {
	AllowedHosts []string
	// Tokens resolves access tokens; nil refuses every MCP request.
	Tokens          Resolver
	RateLimitPerMin int // tool calls per learner per minute, default 60
	// LookupsPerSecond caps failed token lookups across all clients, default 10, so random
	// tokens cannot take the database connections real calls need or keep Neon awake.
	LookupsPerSecond int
	MCP              *mcp.Server
	Logger           *slog.Logger
	Clock            clock.Clock
	// Ready checks what the server depends on; nil means it is not ready.
	Ready        func(context.Context) error
	ReadyTimeout time.Duration // default 2s
	// Dashboard serves /app and everything under it; nil leaves those paths unrouted.
	Dashboard http.Handler
}

// New returns the complete handler.
func New(o Options) http.Handler {
	mcpHandler := mcp.NewStreamableHTTPHandler(
		func(*http.Request) *mcp.Server { return o.MCP },
		&mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true, Logger: o.Logger},
	)
	mux := http.NewServeMux()
	mux.HandleFunc(routeHealth, func(w http.ResponseWriter, _ *http.Request) {
		writeJSON(w, http.StatusOK, `{"ok":true}`)
	})
	ready := &readiness{check: o.Ready, timeout: cmp.Or(o.ReadyTimeout, 2*time.Second), clock: o.Clock}
	mux.HandleFunc(routeReady, func(w http.ResponseWriter, r *http.Request) {
		if !ready.ok(r.Context()) {
			writeJSON(w, http.StatusServiceUnavailable, `{"ok":false}`)
			return
		}
		writeJSON(w, http.StatusOK, `{"ok":true}`)
	})
	limits := newLimits(cmp.Or(o.RateLimitPerMin, 60), o.Clock)
	perSecond := cmp.Or(o.LookupsPerSecond, 10)
	lookups := rate.NewLimiter(rate.Limit(perSecond), 2*perSecond)
	serveMCP := func(w http.ResponseWriter, r *http.Request, token string) {
		if o.Tokens == nil {
			writeJSON(w, http.StatusUnauthorized, `{"error":"unauthorized"}`)
			return
		}
		// Only failed lookups spend the shared budget, so a flood of wrong tokens is stopped
		// before the database while a learner with a valid token is unaffected until then.
		if lookups.TokensAt(o.Clock.Now()) < 1 {
			w.Header().Set("Retry-After", "1")
			writeJSON(w, http.StatusTooManyRequests, `{"error":"too many requests, wait a second"}`)
			return
		}
		user, err := o.Tokens.Resolve(r.Context(), token)
		if errors.Is(err, auth.ErrUnauthorized) {
			lookups.AllowN(o.Clock.Now(), 1)
			writeJSON(w, http.StatusUnauthorized, `{"error":"unauthorized"}`)
			return
		}
		if err != nil {
			o.Logger.ErrorContext(r.Context(), "token lookup failed", "err", logging.Describe(err))
			writeJSON(w, http.StatusServiceUnavailable, `{"error":"try again"}`)
			return
		}
		body, status := readBody(w, r)
		if status != 0 {
			writeJSON(w, status, fmt.Sprintf(`{"error":%q}`, http.StatusText(status)))
			return
		}
		m, ok := method(body)
		if !ok {
			writeJSON(w, http.StatusBadRequest, `{"error":"not a JSON-RPC message"}`)
			return
		}
		if m == "tools/call" && !limits.allow(user) {
			w.Header().Set("Retry-After", "10")
			writeJSON(w, http.StatusTooManyRequests, `{"error":"too many tool calls, wait a few seconds"}`)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		mcpHandler.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), user)))
	}
	mux.HandleFunc(routeMCP, func(w http.ResponseWriter, r *http.Request) {
		serveMCP(w, r, r.PathValue("token"))
	})
	mux.HandleFunc(routeBearer, func(w http.ResponseWriter, r *http.Request) {
		scheme, token, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "Bearer") {
			token = ""
		}
		serveMCP(w, r, token)
	})
	if o.Dashboard != nil {
		// The dashboard routes with a ServeMux of its own, which overwrites r.Pattern. Put the
		// outer pattern back afterwards so the request log still says "dashboard".
		dash := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			outer := r.Pattern
			defer func() { r.Pattern = outer }()
			o.Dashboard.ServeHTTP(w, r)
		})
		mux.Handle(routeApp, dash)
		mux.Handle(routeAppTree, dash)
	}
	return logRequests(o.Logger, o.Clock, checkHost(o.AllowedHosts, o.Logger, mux))
}

// readiness runs at most one check at a time and reuses a result for a few seconds, so an
// unauthenticated endpoint cannot take the database connections the tools need.
type readiness struct {
	check   func(context.Context) error
	timeout time.Duration
	clock   clock.Clock

	mu      sync.Mutex
	at      time.Time
	healthy bool
}

const readyFor = 5 * time.Second

func (rd *readiness) ok(ctx context.Context) bool {
	if rd.check == nil {
		return false
	}
	rd.mu.Lock() // the next caller waits for this check instead of starting another
	defer rd.mu.Unlock()
	if !rd.at.IsZero() && rd.clock.Now().Sub(rd.at) < readyFor {
		return rd.healthy
	}
	ctx, cancel := context.WithTimeout(ctx, rd.timeout)
	defer cancel()
	healthy := rd.check(ctx) == nil // the error can name hosts and users: not logged
	if ctx.Err() != nil && !healthy {
		return false // the caller gave up, or the check timed out: do not keep the answer
	}
	rd.healthy, rd.at = healthy, rd.clock.Now()
	return healthy
}

// Resolver finds the learner an access token belongs to.
type Resolver interface {
	Resolve(ctx context.Context, token string) (uuid.UUID, error)
}

// readBody reads the request body up to the limit. A JSON-RPC batch is refused: one request
// could otherwise start thousands of tool calls at once.
func readBody(w http.ResponseWriter, r *http.Request) ([]byte, int) {
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxBodyBytes))
	var tooBig *http.MaxBytesError
	switch {
	case errors.As(err, &tooBig):
		return nil, http.StatusRequestEntityTooLarge
	case err != nil:
		return nil, http.StatusBadRequest
	case bytes.HasPrefix(bytes.TrimSpace(body), []byte("[")):
		return nil, http.StatusBadRequest
	}
	return body, 0
}

// method reads the JSON-RPC method with the SDK's own decoder. A second decoder could read a
// differently cased key, letting a client pass a tool call off as something else.
func method(body []byte) (string, bool) {
	msg, err := jsonrpc.DecodeMessage(body)
	if err != nil {
		return "", false
	}
	if req, ok := msg.(*jsonrpc.Request); ok {
		return req.Method, true
	}
	return "", true // a response: the SDK rejects it in a stateless server
}

// limits holds one token bucket per learner. Learners are few, so the map is not pruned.
type limits struct {
	mu     sync.Mutex
	perMin int
	clock  clock.Clock
	users  map[uuid.UUID]*rate.Limiter
}

func newLimits(perMin int, c clock.Clock) *limits {
	return &limits{perMin: perMin, clock: c, users: map[uuid.UUID]*rate.Limiter{}}
}

func (l *limits) allow(user uuid.UUID) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	lim, ok := l.users[user]
	if !ok {
		lim = rate.NewLimiter(rate.Limit(float64(l.perMin)/60), l.perMin)
		l.users[user] = lim
	}
	return lim.AllowN(l.clock.Now(), 1)
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = io.WriteString(w, body)
}

// checkHost rejects unexpected Host headers, which stops DNS rebinding.
func checkHost(allowed []string, l *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		host := r.Host
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		for _, a := range allowed {
			if strings.EqualFold(a, host) {
				next.ServeHTTP(w, r)
				return
			}
		}
		l.WarnContext(r.Context(), "host rejected", "host", host[:min(len(host), 100)])
		writeJSON(w, http.StatusForbidden, `{"error":"forbidden host"}`)
	})
}

type statusRecorder struct {
	http.ResponseWriter
	status  int
	started bool
}

func (s *statusRecorder) WriteHeader(code int) {
	s.status, s.started = code, true
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusRecorder) Write(b []byte) (int, error) {
	s.started = true
	return s.ResponseWriter.Write(b)
}

// Unwrap lets http.ResponseController reach the underlying writer.
func (s *statusRecorder) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// logRequests writes one line per request and turns panics into a 500. It logs the matched
// route, never the path: a mistyped connector URL still contains the token. For the same
// reason it logs a panic's type and stack but not its value, which could hold learner text.
func logRequests(l *slog.Logger, c clock.Clock, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := c.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		defer func() {
			level := slog.LevelInfo
			attrs := []any{"method", r.Method, "route", routeLabel(r.Pattern)}
			v := recover()
			if v != nil {
				level = slog.LevelError
				attrs = append(attrs, "panic", fmt.Sprintf("%T", v), "stack", logging.PanicStack())
				if !rec.started {
					writeJSON(rec, http.StatusInternalServerError, `{"error":"internal error"}`)
				}
			}
			attrs = append(attrs, "status", rec.status, "duration_ms", clock.Millis(c, start))
			l.Log(r.Context(), level, "request", attrs...)
			if v != nil && rec.status != http.StatusInternalServerError {
				panic(http.ErrAbortHandler) // the reply is already partly sent: drop the connection
			}
		}()
		next.ServeHTTP(rec, r)
	})
}

func routeLabel(pattern string) string {
	switch pattern {
	case routeHealth:
		return "healthz"
	case routeReady:
		return "readyz"
	case routeMCP, routeBearer:
		return "mcp"
	case routeApp, routeAppTree:
		return "dashboard"
	}
	return "unmatched"
}

// Serve handles requests on ln until ctx ends, then waits up to timeout for in-flight requests.
// Requests still running after that are cut off, which cancels their contexts.
func Serve(ctx context.Context, ln net.Listener, h http.Handler, timeout time.Duration, l *slog.Logger) error {
	srv := &http.Server{
		ErrorLog:          slog.NewLogLogger(l.Handler(), slog.LevelError),
		Handler:           h,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	failed := make(chan error, 1)
	go func() { failed <- srv.Serve(ln) }()
	select {
	case err := <-failed:
		return fmt.Errorf("serve: %w", err)
	case <-ctx.Done():
	}
	l.InfoContext(ctx, "stopping", "timeout", timeout.String())
	stop, cancel := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancel()
	if err := srv.Shutdown(stop); err != nil {
		return errors.Join(fmt.Errorf("shutdown: %w", err), srv.Close())
	}
	if err := <-failed; !errors.Is(err, http.ErrServerClosed) {
		return fmt.Errorf("serve: %w", err)
	}
	return nil
}
