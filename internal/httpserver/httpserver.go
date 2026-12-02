// Package httpserver wires the HTTP routes and their protections, and runs the server.
package httpserver

import (
	"cmp"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/logging"
)

const (
	maxBodyBytes = 256 << 10
	routeHealth  = "GET /healthz"
	routeReady   = "GET /readyz"
	routeMCP     = "/mcp/u/{token}"
)

// Options are the dependencies of the HTTP handler.
type Options struct {
	AllowedHosts []string
	SpikeToken   string
	MCP          *mcp.Server
	Logger       *slog.Logger
	Clock        clock.Clock
	// Ready checks what the server depends on; nil means it is not ready.
	Ready        func(context.Context) error
	ReadyTimeout time.Duration // default 2s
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
	mux.HandleFunc(routeReady, func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), cmp.Or(o.ReadyTimeout, 2*time.Second))
		defer cancel()
		if o.Ready == nil || o.Ready(ctx) != nil { // the error can name hosts and users: not logged
			writeJSON(w, http.StatusServiceUnavailable, `{"ok":false}`)
			return
		}
		writeJSON(w, http.StatusOK, `{"ok":true}`)
	})
	mux.HandleFunc(routeMCP, func(w http.ResponseWriter, r *http.Request) {
		if !tokenMatches(o.SpikeToken, r.PathValue("token")) {
			writeJSON(w, http.StatusUnauthorized, `{"error":"unauthorized"}`)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBodyBytes)
		mcpHandler.ServeHTTP(w, r)
	})
	return logRequests(o.Logger, o.Clock, checkHost(o.AllowedHosts, o.Logger, mux))
}

// tokenMatches compares digests so neither the content nor the length leaks through timing.
// An unset token matches nothing.
func tokenMatches(want, got string) bool {
	a, b := sha256.Sum256([]byte(want)), sha256.Sum256([]byte(got))
	return want != "" && subtle.ConstantTimeCompare(a[:], b[:]) == 1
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
	case routeMCP:
		return "mcp"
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
