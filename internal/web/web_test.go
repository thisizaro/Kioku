package web

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/app"
	"github.com/thisizaro/kioku/internal/auth"
	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/srs"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

type clockAt struct{ t time.Time }

func (c *clockAt) Now() time.Time { return c.t }

type site struct {
	h          http.Handler
	clk        *clockAt
	lessons    *app.Lessons
	user       uuid.UUID
	dash, conn string
}

const pepper = "pepper-for-tests-only-0123456789abcdef"

func newSite(t *testing.T, secure bool) *site {
	t.Helper()
	db := memstore.New()
	clk := &clockAt{time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)}
	svc := &auth.Service{DB: db, Pepper: pepper, Clock: clk}
	id, tokens, err := svc.CreateUser(context.Background(), "Aranya <b>", "Asia/Kolkata")
	if err != nil {
		t.Fatal(err)
	}
	l := app.NewLessons(db, clk, srs.NewScheduler())
	h := New(Options{Lessons: l, Tokens: svc.ForLabel(auth.LabelDashboard), Secret: []byte(strings.Repeat("s", 32)), Secure: secure,
		Clock: clk, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	return &site{h: h, clk: clk, lessons: l, user: id, dash: tokens[auth.LabelDashboard], conn: tokens[auth.LabelConnector]}
}

func (s *site) do(t *testing.T, method, path string, form url.Values, cookie *http.Cookie, origin string) *httptest.ResponseRecorder {
	t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	r := httptest.NewRequestWithContext(context.Background(), method, "http://kioku.test"+path, body)
	if form != nil {
		r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	s.h.ServeHTTP(w, r)
	return w
}

func (s *site) login(t *testing.T) *http.Cookie {
	t.Helper()
	w := s.do(t, "POST", "/app/login", url.Values{"token": {s.dash}}, nil, "http://kioku.test")
	if w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/app" {
		t.Fatalf("login: %d %v", w.Code, w.Header())
	}
	for _, c := range w.Result().Cookies() {
		if c.Name == cookieName {
			return c
		}
	}
	t.Fatal("no session cookie")
	return nil
}

func TestLoginSetsAHardenedCookie(t *testing.T) {
	s := newSite(t, true)
	c := s.login(t)
	if !c.HttpOnly || !c.Secure || c.SameSite != http.SameSiteLaxMode || c.MaxAge != 30*24*3600 || c.Path != "/app" {
		t.Errorf("%+v", c)
	}
	if strings.Contains(c.Value, s.dash) || strings.Contains(c.Value, s.user.String()) {
		t.Error("the cookie carries the token or a readable user id")
	}
	if insecure := newSite(t, false).login(t); insecure.Secure {
		t.Error("Secure set for a plain http deployment")
	}
}

func TestLoginRefusesWrongTokens(t *testing.T) {
	s := newSite(t, false)
	for name, tok := range map[string]string{"empty": "", "random": strings.Repeat("A", 43), "connector token": s.conn} {
		w := s.do(t, "POST", "/app/login", url.Values{"token": {tok}}, nil, "")
		if w.Code != http.StatusUnauthorized || len(w.Result().Cookies()) != 0 || !strings.Contains(w.Body.String(), "not recognised") {
			t.Errorf("%s: %d %q", name, w.Code, w.Body.String())
		}
	}
}

func TestPostsFromAnotherSiteAreRefused(t *testing.T) {
	s := newSite(t, false)
	if w := s.do(t, "POST", "/app/login", url.Values{"token": {s.dash}}, nil, "https://evil.example"); w.Code != http.StatusForbidden {
		t.Errorf("login: %d", w.Code)
	}
	c := s.login(t)
	if w := s.do(t, "POST", "/app/logout", url.Values{}, c, "https://evil.example"); w.Code != http.StatusForbidden {
		t.Errorf("logout: %d", w.Code)
	}
}

func TestPagesNeedASession(t *testing.T) {
	s := newSite(t, false)
	good := s.login(t)
	tampered := *good
	tampered.Value = good.Value[:len(good.Value)-2] + "xx"
	for _, path := range []string{"/app", "/app/words", "/app/mistakes", "/app/plan", "/app/sessions"} {
		for name, c := range map[string]*http.Cookie{"none": nil, "tampered": &tampered, "garbage": {Name: cookieName, Value: "a.b"}} {
			if w := s.do(t, "GET", path, nil, c, ""); w.Code != http.StatusSeeOther || w.Header().Get("Location") != "/app/login" {
				t.Errorf("%s with %s cookie: %d", path, name, w.Code)
			}
		}
		if w := s.do(t, "GET", path, nil, good, ""); w.Code != http.StatusOK {
			t.Errorf("%s: %d", path, w.Code)
		}
	}
	s.clk.t = s.clk.t.Add(31 * 24 * time.Hour)
	if w := s.do(t, "GET", "/app", nil, good, ""); w.Code != http.StatusSeeOther {
		t.Errorf("an expired cookie still works: %d", w.Code)
	}
}

func TestLogoutClearsTheCookie(t *testing.T) {
	s := newSite(t, false)
	w := s.do(t, "POST", "/app/logout", url.Values{}, s.login(t), "")
	cs := w.Result().Cookies()
	if w.Code != http.StatusSeeOther || len(cs) != 1 || cs[0].MaxAge >= 0 || cs[0].Value != "" {
		t.Errorf("%d %+v", w.Code, cs)
	}
}

func seed(t *testing.T, s *site) {
	t.Helper()
	ctx := context.Background()
	if _, err := s.lessons.Words.Add(ctx, s.user, "", []app.WordInput{{Word: "探す", Reading: "さがす", Meaning: "to look for"}, {Word: "便利", Reading: "べんり", Meaning: "convenient"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.lessons.LogMistakes(ctx, s.user, "", []app.MistakeInput{{PatternKey: "particle-ni-vs-de", Category: "particle",
		Description: "に for the place of an action", Wrong: "学校に勉強します", Right: "学校で勉強します"}}); err != nil {
		t.Fatal(err)
	}
	s.clk.t = s.clk.t.Add(20 * time.Minute)
	stretch, switches := 4.5, 2
	if _, err := s.lessons.End(ctx, s.user, app.EndInput{Summary: "Talked about <script>alert(1)</script> anime.", NextPlan: "Practise で.",
		LongestJPStretchMin: &stretch, EnglishSwitches: &switches}); err != nil {
		t.Fatal(err)
	}
	s.clk.t = s.clk.t.Add(24 * time.Hour)
	stretch2 := 6.0
	if _, err := s.lessons.End(ctx, s.user, app.EndInput{Summary: "Ordered food.", LongestJPStretchMin: &stretch2}); err != nil {
		t.Fatal(err)
	}
}

func TestPagesShowTheLearnersData(t *testing.T) {
	s := newSite(t, false)
	seed(t, s)
	c := s.login(t)
	for path, wants := range map[string][]string{
		"/app":                    {"おかえり, Aranya &lt;b&gt;", "speaking this week", "Streak", "Due today", "Ordered food.", "Last lesson, today", "No course plan yet", "Last lesson saved "},
		"/app/words":              {"探す", "さがす", "convenient", "2 of 2"},
		"/app/words?q=convenient": {"便利"},
		"/app/words?filter=due":   {"Due"},
		"/app/mistakes":           {"particle-ni-vs-de", "学校に勉強します", "学校で勉強します", "active"},
		"/app/plan":               {"No course plan yet"},
		"/app/sessions":           {"Ordered food.", "<svg", "polyline", "&lt;script&gt;"},
	} {
		w := s.do(t, "GET", path, nil, c, "")
		body := w.Body.String()
		if w.Code != http.StatusOK {
			t.Errorf("%s: %d", path, w.Code)
		}
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s: missing %q", path, want)
			}
		}
		if strings.Contains(body, "<script>") {
			t.Errorf("%s: learner text is not escaped", path)
		}
		h := w.Header()
		if !strings.Contains(h.Get("Content-Security-Policy"), "default-src 'none'") || h.Get("X-Content-Type-Options") != "nosniff" ||
			h.Get("Cache-Control") != "no-store" || h.Get("Referrer-Policy") != "same-origin" {
			t.Errorf("%s: headers %v", path, h)
		}
	}
	if w := s.do(t, "GET", "/app/words?filter=nope", nil, c, ""); w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), "filter") {
		t.Errorf("bad filter: %d", w.Code)
	}
}

func TestPlanPageShowsUnits(t *testing.T) {
	s := newSite(t, false)
	in := app.PlanInput{Title: "3 months", Goal: "basic conversation"}
	for w := 1; w <= 3; w++ {
		in.Units = append(in.Units, app.UnitInput{Week: w, Situation: "situation " + string(rune('A'+w-1)), CanDo: "I can do it", Checkpoint: "chat"})
	}
	if _, err := s.lessons.SetCoursePlan(context.Background(), s.user, in); err != nil {
		t.Fatal(err)
	}
	c := s.login(t)
	for path, wants := range map[string][]string{
		"/app/plan": {"3 months", "situation A", "situation C", "current", "upcoming"},
		"/app":      {"Week 1 of 3", "situation A", "0 of 20"},
	} {
		body := s.do(t, "GET", path, nil, c, "").Body.String()
		for _, want := range wants {
			if !strings.Contains(body, want) {
				t.Errorf("%s: missing %q", path, want)
			}
		}
	}
}

func TestStylesheetIsServed(t *testing.T) {
	s := newSite(t, false)
	w := s.do(t, "GET", "/app/static/style.css", nil, nil, "")
	if w.Code != http.StatusOK || !strings.HasPrefix(w.Header().Get("Content-Type"), "text/css") || w.Body.Len() < 100 {
		t.Errorf("%d %q", w.Code, w.Header().Get("Content-Type"))
	}
}

func TestSparkline(t *testing.T) {
	f := func(v float64) *float64 { return &v }
	if got := sparkline([]*float64{f(1), nil, f(3)}); got.Points != "0,20 100,0" || got.Empty {
		t.Errorf("%+v", got)
	}
	if got := sparkline([]*float64{nil, nil}); !got.Empty {
		t.Errorf("%+v", got)
	}
	if got := sparkline([]*float64{f(2), f(2)}); got.Points != "0,10 100,10" {
		t.Errorf("flat: %+v", got)
	}
}

func TestCorrectLoginsDoNotSpendTheFailedBudget(t *testing.T) {
	s := newSite(t, false)
	wrong := func() int {
		return s.do(t, "POST", "/app/login", url.Values{"token": {strings.Repeat("A", 43)}}, nil, "").Code
	}
	for i := range failedBurst - 1 {
		if code := wrong(); code != http.StatusUnauthorized {
			t.Fatalf("failure %d: %d", i+1, code)
		}
	}
	for range 3 * failedBurst {
		s.login(t)
	}
	if code := wrong(); code != http.StatusUnauthorized {
		t.Errorf("the last failure in the budget: %d, want 401", code)
	}
	if code := wrong(); code != http.StatusTooManyRequests {
		t.Errorf("one failure over the budget: %d, want 429", code)
	}
}

// gate holds every token check until all n requests are inside it (or a moment passes), so
// parallel requests that were all let in by a check-then-spend limiter are still in flight
// when the first of them spends.
type gate struct {
	n       int
	mu      sync.Mutex
	entered int
	open    chan struct{}
}

func (g *gate) Resolve(context.Context, string) (uuid.UUID, error) {
	g.mu.Lock()
	g.entered++
	if g.entered == g.n {
		close(g.open)
	}
	g.mu.Unlock()
	select {
	case <-g.open:
	case <-time.After(300 * time.Millisecond):
	}
	return uuid.Nil, auth.ErrUnauthorized
}

func TestParallelFailedLoginsCannotExceedTheBudget(t *testing.T) {
	const n = 40
	g := &gate{n: n, open: make(chan struct{})}
	clk := &clockAt{time.Date(2026, 12, 9, 14, 0, 0, 0, time.UTC)}
	h := New(Options{Lessons: nil, Tokens: g, Secret: []byte(strings.Repeat("s", 32)), Clock: clk,
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	var wg sync.WaitGroup
	var mu sync.Mutex
	codes := map[int]int{}
	for range n {
		wg.Add(1)
		go func() {
			defer wg.Done()
			r := httptest.NewRequestWithContext(context.Background(), "POST", "http://kioku.test/app/login",
				strings.NewReader(url.Values{"token": {"x"}}.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			mu.Lock()
			codes[w.Code]++
			mu.Unlock()
		}()
	}
	wg.Wait()
	if codes[http.StatusUnauthorized] != failedBurst || codes[http.StatusTooManyRequests] != n-failedBurst {
		t.Errorf("status codes %v, want %d x 401 and %d x 429", codes, failedBurst, n-failedBurst)
	}
}

func TestTodayForAFirstVisit(t *testing.T) {
	s := newSite(t, false)
	c := s.login(t)
	get := func() string {
		t.Helper()
		w := s.do(t, "GET", "/app", nil, c, "")
		if w.Code != http.StatusOK {
			t.Fatalf("%d", w.Code)
		}
		return w.Body.String()
	}
	body := get()
	for _, want := range []string{"はじめまして, Aranya &lt;b&gt;", "Start your first lesson: open Claude and say &#39;Let&#39;s practise Japanese&#39;."} {
		if !strings.Contains(body, want) {
			t.Errorf("no words: missing %q in %s", want, body)
		}
	}
	for _, not := range []string{"おかえり", "Due today", "Due by tomorrow", "speaking this week", "No course plan yet", "No lessons yet", "Last lesson saved", "Your first words"} {
		if strings.Contains(body, not) {
			t.Errorf("no words: unexpected %q", not)
		}
	}
	if _, err := s.lessons.Words.Add(context.Background(), s.user, "", []app.WordInput{{Word: "猫", Reading: "ねこ", Meaning: "cat"}}); err != nil {
		t.Fatal(err)
	}
	body = get()
	if !strings.Contains(body, "Your first words come back tomorrow.") || strings.Contains(body, "Start your first lesson") || strings.Contains(body, "おかえり") {
		t.Errorf("words, none due: %s", body)
	}
}

func TestSavedLine(t *testing.T) {
	ist := time.FixedZone("IST", 5*3600+1800)
	at := time.Date(2026, 12, 8, 19, 42, 0, 0, ist) // a Tuesday
	today := domain.LocalDate(at, ist)
	for _, c := range []struct {
		name  string
		in    app.SavedLesson
		today domain.Date
		want  string
	}{
		{"all, today", app.SavedLesson{At: at, Words: 3, Reviews: 12, Mistakes: 2}, today, "Last lesson saved today 19:42 · 3 words · 12 reviews · 2 mistakes"},
		{"singular, yesterday", app.SavedLesson{At: at, Words: 1, Reviews: 1, Mistakes: 1}, today.AddDays(1), "Last lesson saved yesterday 19:42 · 1 word · 1 review · 1 mistake"},
		{"zero parts dropped", app.SavedLesson{At: at, Reviews: 4}, today.AddDays(3), "Last lesson saved Tue 19:42 · 4 reviews"},
		{"all zero", app.SavedLesson{At: at}, today, "Last lesson saved today 19:42"},
	} {
		if got := savedLine(&c.in, c.today); got != c.want {
			t.Errorf("%s: got %q want %q", c.name, got, c.want)
		}
	}
	if savedLine(nil, today) != "" {
		t.Error("no lesson, no line")
	}
}

func TestHeroNumberAndLabel(t *testing.T) {
	var b strings.Builder
	for _, c := range []struct {
		name string
		v    app.TodayView
		want []string
		not  []string
	}{
		{"minutes", app.TodayView{Last: &app.LastSession{}, SpeakingMinutes: 12}, []string{`<span class="num">12 min</span>`, "speaking this week"}, []string{"No speaking yet"}},
		{"zero", app.TodayView{Last: &app.LastSession{}}, []string{"No speaking yet this week"}, []string{"0 min", "speaking this week<"}},
	} {
		b.Reset()
		if err := parsePages()["today"].ExecuteTemplate(&b, "content", todayOf(c.v)); err != nil {
			t.Fatal(err)
		}
		for _, w := range c.want {
			if !strings.Contains(b.String(), w) {
				t.Errorf("%s: missing %q in %s", c.name, w, b.String())
			}
		}
		for _, n := range c.not {
			if strings.Contains(b.String(), n) {
				t.Errorf("%s: unexpected %q", c.name, n)
			}
		}
	}
}

func TestLoginPageHasNoCommands(t *testing.T) {
	s := newSite(t, false)
	body := s.do(t, "GET", "/app/login", nil, nil, "").Body.String()
	for _, want := range []string{"Paste the dashboard token you saved when your account was created.", "Lost it? Make a new one: see Token rotation in the README."} {
		if !strings.Contains(body, want) {
			t.Errorf("missing %q", want)
		}
	}
	for _, not := range []string{"kioku token", "<code>"} {
		if strings.Contains(body, not) {
			t.Errorf("unexpected %q", not)
		}
	}
}
