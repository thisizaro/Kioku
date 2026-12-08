// Package web serves the dashboard: server-rendered pages under /app that read through the
// same app services as the MCP tools (ARCHITECTURE 12.1). It holds no business logic.
package web

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"time"

	"github.com/google/uuid"
	"golang.org/x/time/rate"

	"github.com/thisizaro/kioku/internal/app"
	"github.com/thisizaro/kioku/internal/auth"
	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/logging"
)

//go:embed templates/*.html
var templateFS embed.FS

//go:embed static
var staticFS embed.FS

const (
	cookieName   = "kioku_session"
	cookieMaxAge = 30 * 24 * time.Hour
	maxFormBytes = 4 << 10
	csp          = "default-src 'none'; style-src 'self'; img-src 'self'; form-action 'self'; frame-ancestors 'none'; base-uri 'none'"
	failedPerSec = 1
	failedBurst  = 5
)

// Resolver checks a dashboard token.
type Resolver interface {
	Resolve(ctx context.Context, token string) (uuid.UUID, error)
}

// Options are the dashboard's dependencies.
type Options struct {
	Lessons *app.Lessons
	Tokens  Resolver // dashboard tokens only
	Secret  []byte   // signs the session cookie; at least 32 bytes
	Secure  bool     // send the cookie over https only
	Clock   clock.Clock
	Logger  *slog.Logger
}

type server struct {
	Options
	pages  map[string]*template.Template
	failed *rate.Limiter
}

// New returns the handler for /app and everything under it.
func New(o Options) http.Handler {
	s := &server{Options: o, pages: parsePages(), failed: rate.NewLimiter(failedPerSec, failedBurst)}
	static, err := fs.Sub(staticFS, "static")
	if err != nil {
		panic(err) // the embedded tree is fixed at build time
	}
	mux := http.NewServeMux()
	mux.Handle("GET /app/static/", http.StripPrefix("/app/static/", http.FileServerFS(static)))
	mux.HandleFunc("GET /app/login", func(w http.ResponseWriter, r *http.Request) { s.render(w, r, http.StatusOK, "login", nil) })
	mux.HandleFunc("POST /app/login", s.login)
	mux.HandleFunc("POST /app/logout", s.logout)
	mux.HandleFunc("GET /app", s.page("today", func(ctx context.Context, user uuid.UUID, _ *http.Request) (any, error) {
		v, err := s.Lessons.Today(ctx, user)
		return todayOf(v), err
	}))
	mux.HandleFunc("GET /app/words", s.page("words", func(ctx context.Context, user uuid.UUID, r *http.Request) (any, error) {
		q, filter := r.URL.Query().Get("q"), r.URL.Query().Get("filter")
		list, err := s.Lessons.WordList(ctx, user, q, filter)
		return wordsPage{WordList: list, Query: q, Filter: filter, Filters: app.WordFilters}, err
	}))
	mux.HandleFunc("GET /app/mistakes", s.page("mistakes", func(ctx context.Context, user uuid.UUID, _ *http.Request) (any, error) {
		return s.Lessons.MistakeList(ctx, user)
	}))
	mux.HandleFunc("GET /app/plan", s.page("plan", func(ctx context.Context, user uuid.UUID, _ *http.Request) (any, error) {
		return s.Lessons.PlanView(ctx, user)
	}))
	mux.HandleFunc("GET /app/sessions", s.page("sessions", func(ctx context.Context, user uuid.UUID, _ *http.Request) (any, error) {
		rows, err := s.Lessons.SessionLog(ctx, user)
		return sessionsPage(rows), err
	}))
	return headers(mux)
}

// headers adds the security headers every dashboard response carries.
func headers(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("Content-Security-Policy", csp)
		h.Set("X-Content-Type-Options", "nosniff")
		// same-origin, not no-referrer: under no-referrer browsers send "Origin: null" on form
		// posts, which the same-origin check must refuse, so nobody could sign in.
		h.Set("Referrer-Policy", "same-origin")
		h.Set("X-Frame-Options", "DENY")
		if r.URL.Path != "/app/static/style.css" {
			h.Set("Cache-Control", "no-store")
		}
		next.ServeHTTP(w, r)
	})
}

// sameOrigin refuses form posts sent by another site. Browsers send Origin on POST; a
// request without one (a script, curl) has no cookies of the victim to abuse.
func sameOrigin(r *http.Request) bool {
	o := r.Header.Get("Origin")
	if o == "" {
		return true
	}
	u, err := url.Parse(o)
	return err == nil && u.Host == r.Host
}

func (s *server) login(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxFormBytes)
	if err := r.ParseForm(); err != nil {
		s.render(w, r, http.StatusBadRequest, "login", "That form was too large.")
		return
	}
	// Failed logins share one budget, so guessing is slow and the database stays free. One
	// token is reserved before the check, in a single step, so parallel guesses cannot all be
	// let in by a check that none of them has spent yet. A correct login or a failure that is
	// not the token's fault gives the token back; a rejected token keeps it spent.
	now := s.Clock.Now()
	res := s.failed.ReserveN(now, 1)
	if !res.OK() || res.DelayFrom(now) > 0 {
		res.CancelAt(now)
		w.Header().Set("Retry-After", "5")
		s.render(w, r, http.StatusTooManyRequests, "login", "Too many attempts. Wait a few seconds.")
		return
	}
	user, err := s.Tokens.Resolve(r.Context(), r.PostForm.Get("token"))
	if errors.Is(err, auth.ErrUnauthorized) {
		s.render(w, r, http.StatusUnauthorized, "login", "That token was not recognised.")
		return
	}
	res.CancelAt(now)
	if err != nil {
		s.Logger.ErrorContext(r.Context(), "dashboard login failed", "err", logging.Describe(err))
		s.render(w, r, http.StatusServiceUnavailable, "login", "Kioku could not check the token. Try again.")
		return
	}
	http.SetCookie(w, s.cookie(s.sign(user, s.Clock.Now().Add(cookieMaxAge)), int(cookieMaxAge/time.Second)))
	http.Redirect(w, r, "/app", http.StatusSeeOther)
}

func (s *server) logout(w http.ResponseWriter, r *http.Request) {
	if !sameOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	http.SetCookie(w, s.cookie("", -1))
	http.Redirect(w, r, "/app/login", http.StatusSeeOther)
}

// cookie is the session cookie: HttpOnly, SameSite=Lax, scoped to /app. Secure follows
// PUBLIC_BASE_URL, so it is true for every https deployment and false only for a local http
// run (DEC-0045).
func (s *server) cookie(value string, maxAge int) *http.Cookie {
	return &http.Cookie{Name: cookieName, Value: value, Path: "/app", MaxAge: maxAge, HttpOnly: true, //nolint:gosec // G124: Secure comes from config, see above
		Secure: s.Secure, SameSite: http.SameSiteLaxMode}
}

// sign makes the cookie value: base64(user id, expiry) "." base64(HMAC-SHA256 of both).
func (s *server) sign(user uuid.UUID, expires time.Time) string {
	payload := make([]byte, 24)
	copy(payload, user[:])
	binary.BigEndian.PutUint64(payload[16:], uint64(expires.Unix())) //nolint:gosec // a time after 1970 is never negative
	mac := hmac.New(sha256.New, s.Secret)
	mac.Write(payload)
	enc := base64.RawURLEncoding
	return enc.EncodeToString(payload) + "." + enc.EncodeToString(mac.Sum(nil))
}

// session returns the signed-in user, if the cookie is genuine and not expired.
func (s *server) session(r *http.Request) (uuid.UUID, bool) {
	c, err := r.Cookie(cookieName)
	if err != nil {
		return uuid.Nil, false
	}
	enc := base64.RawURLEncoding
	p, m, ok := bytes.Cut([]byte(c.Value), []byte("."))
	if !ok {
		return uuid.Nil, false
	}
	payload, err1 := enc.DecodeString(string(p))
	sum, err2 := enc.DecodeString(string(m))
	if err1 != nil || err2 != nil || len(payload) != 24 {
		return uuid.Nil, false
	}
	mac := hmac.New(sha256.New, s.Secret)
	mac.Write(payload)
	if !hmac.Equal(sum, mac.Sum(nil)) {
		return uuid.Nil, false
	}
	if expires := int64(binary.BigEndian.Uint64(payload[16:])); s.Clock.Now().Unix() >= expires { //nolint:gosec // signed by us, fits int64
		return uuid.Nil, false
	}
	var user uuid.UUID
	copy(user[:], payload[:16])
	return user, true
}

// page wraps a read: it requires a session, loads the data and renders the template.
func (s *server) page(name string, load func(context.Context, uuid.UUID, *http.Request) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		user, ok := s.session(r)
		if !ok {
			http.Redirect(w, r, "/app/login", http.StatusSeeOther)
			return
		}
		data, err := load(r.Context(), user, r)
		var k *domain.KiokuError
		switch {
		case errors.As(err, &k):
			s.render(w, r, http.StatusBadRequest, "problem", k.Error())
			return
		case err != nil:
			s.Logger.ErrorContext(r.Context(), "dashboard page failed", "page", name, "user_id", user.String(), "err", logging.Describe(err))
			s.render(w, r, http.StatusInternalServerError, "problem", "Kioku could not load this page. Try again.")
			return
		}
		s.render(w, r, http.StatusOK, name, data)
	}
}

func (s *server) render(w http.ResponseWriter, r *http.Request, status int, name string, data any) {
	var buf bytes.Buffer
	if err := s.pages[name].ExecuteTemplate(&buf, "layout", map[string]any{"Page": name, "Data": data}); err != nil {
		s.Logger.ErrorContext(r.Context(), "dashboard template failed", "page", name, "err", logging.Describe(err))
		http.Error(w, "internal error", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(buf.Bytes())
}
