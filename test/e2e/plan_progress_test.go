//go:build integration

package e2e

import (
	"context"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thisizaro/kioku/internal/auth"
)

// callFail calls a tool that must fail and returns the error text Claude would read.
func callFail(t *testing.T, cs *mcp.ClientSession, name string, args any) string {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: protocol error: %v", name, err)
	}
	if !res.IsError {
		t.Fatalf("%s succeeded, want a tool error: %+v", name, res.StructuredContent)
	}
	return res.Content[0].(*mcp.TextContent).Text
}

// sub returns the nested object at key, failing the test when it is absent or not an object.
func sub(t *testing.T, m map[string]any, key string) map[string]any {
	t.Helper()
	v, ok := m[key].(map[string]any)
	if !ok {
		t.Fatalf("%q is %T (%v), want an object in %v", key, m[key], m[key], m)
	}
	return v
}

func units(n int) []map[string]any {
	situations := []string{"introduce yourself", "order at a cafe", "ask for directions"}
	out := make([]map[string]any, n)
	for i := range out {
		out[i] = map[string]any{"week": i + 1, "situation": situations[i%len(situations)],
			"grammar_points": []string{"X wa Y desu"}, "target_words": 20,
			"can_do": "I can do week " + string(rune('1'+i)), "checkpoint": "Chat for two minutes"}
	}
	return out
}

func plan(replace bool) map[string]any {
	in := map[string]any{"title": "Basic conversation", "goal": "Hold a short chat", "units": units(3)}
	if replace {
		in["replace_existing"] = true
	}
	return in
}

func TestPlanJourneyEndToEnd(t *testing.T) {
	h := start(t)
	cs := h.client(t, h.toks[auth.LabelConnector])

	// Before any plan the course is null.
	if st, _ := call(t, cs, "start_session", map[string]any{}); st["course"] != nil {
		t.Fatalf("course before a plan: %v", st["course"])
	}

	saved, _ := call(t, cs, "set_course_plan", plan(false))
	if saved["title"] != "Basic conversation" || saved["total_weeks"] != 3.0 || saved["current_week"] != 1.0 ||
		saved["start_date"] == "" || saved["end_date"] == "" || saved["start_date"] == saved["end_date"] {
		t.Fatalf("saved plan: %v", saved)
	}

	st, _ := call(t, cs, "start_session", map[string]any{})
	sid := st["session_id"].(string)
	c := sub(t, st, "course")
	if c["week"] != 1.0 || c["total_weeks"] != 3.0 || c["situation"] != "introduce yourself" ||
		c["words_added"] != 0.0 || c["words_target"] != 20.0 || c["pace"] != "on_track" || c["weeks_behind"] != 0.0 {
		t.Fatalf("course in start_session: %v", c)
	}

	call(t, cs, "add_words", map[string]any{"session_id": sid, "words": []map[string]any{
		{"word": "名前", "reading": "なまえ", "meaning": "name"}}})
	again, _ := call(t, cs, "start_session", map[string]any{})
	if again["resumed"] != true || sub(t, again, "course")["words_added"] != 1.0 {
		t.Fatalf("words_added after one word: %v", again["course"])
	}

	// Replacing without confirmation names the field Claude must set.
	if msg := callFail(t, cs, "set_course_plan", plan(false)); !strings.Contains(msg, "replace_existing") {
		t.Errorf("replace without confirmation: %q", msg)
	}
	if now, _ := call(t, cs, "start_session", map[string]any{}); sub(t, now, "course")["week"] != 1.0 {
		t.Errorf("a refused replace changed the plan: %v", now["course"])
	}

	end := map[string]any{"session_id": sid, "summary": "Unit one went well.", "minutes": 15, "unit_completed": true}
	first, _ := call(t, cs, "end_session", end)
	fc := sub(t, first, "course")
	next := sub(t, fc, "next_unit")
	if fc["unit_completed"] != true || next["week"] != 2.0 || next["situation"] != "order at a cafe" {
		t.Fatalf("end_session course: %v", fc)
	}

	// A retry of the same lesson must not complete week 2 as well.
	retry, _ := call(t, cs, "end_session", end)
	if retry["session_id"] != first["session_id"] {
		t.Errorf("retry made another lesson: %v vs %v", retry["session_id"], first["session_id"])
	}
	if rc, ok := retry["course"].(map[string]any); ok {
		if n, ok := rc["next_unit"].(map[string]any); ok && n["week"] == 3.0 {
			t.Errorf("retry advanced to week 3: %v", rc)
		}
	}
	nxt, _ := call(t, cs, "start_session", map[string]any{})
	if w := sub(t, nxt, "course")["week"]; w != 2.0 {
		t.Errorf("current week after a retried end_session: %v, want 2", w)
	}

	// With the learner's agreement the plan is replaced and week 1 is current again.
	rep, _ := call(t, cs, "set_course_plan", plan(true))
	if rep["current_week"] != 1.0 || rep["total_weeks"] != 3.0 {
		t.Errorf("replaced plan: %v", rep)
	}
}

func TestPlanRejectsBadInput(t *testing.T) {
	h := start(t)
	cs := h.client(t, h.toks[auth.LabelConnector])
	tests := []struct {
		name, want string
		mutate     func(map[string]any)
	}{
		{"no units", "units", func(m map[string]any) { m["units"] = []map[string]any{} }},
		{"53 units", "units", func(m map[string]any) { m["units"] = units(53) }},
		{"gap in weeks", "week", func(m map[string]any) {
			u := units(3)
			u[2]["week"] = 5
			m["units"] = u
		}},
		{"bad start date", "start_date", func(m map[string]any) { m["start_date"] = "2026-13-40" }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			in := plan(false)
			tc.mutate(in)
			if msg := callFail(t, cs, "set_course_plan", in); !strings.Contains(msg, tc.want) {
				t.Errorf("error %q does not mention %q", msg, tc.want)
			}
		})
	}
	// Nothing was saved by the failures, so a plain save still works.
	call(t, cs, "set_course_plan", plan(false))
}

func TestPlansAreIsolated(t *testing.T) {
	h := start(t)
	a, b := h.client(t, h.toks[auth.LabelConnector]), h.client(t, h.other)
	call(t, a, "set_course_plan", plan(false))
	if st, _ := call(t, b, "start_session", map[string]any{}); st["course"] != nil {
		t.Errorf("b sees a's course: %v", st["course"])
	}
	if p, _ := call(t, b, "get_progress", map[string]any{}); p["course"] != nil {
		t.Errorf("b sees a's course in progress: %v", p["course"])
	}
	// b can save its own plan without needing replace_existing.
	call(t, b, "set_course_plan", plan(false))
}

func TestGetProgressEndToEnd(t *testing.T) {
	h := start(t)
	cs := h.client(t, h.toks[auth.LabelConnector])

	// Empty state: zeros, empty lists and no course.
	empty, _ := call(t, cs, "get_progress", map[string]any{})
	if pr := sub(t, empty, "practice"); pr["sessions"] != 0.0 || pr["minutes"] != 0.0 ||
		sub(t, pr, "streak")["current"] != 0.0 || empty["course"] != nil {
		t.Errorf("empty progress: %v", empty)
	}

	call(t, cs, "set_course_plan", plan(false))
	st, _ := call(t, cs, "start_session", map[string]any{})
	sid := st["session_id"].(string)
	call(t, cs, "end_session", map[string]any{"session_id": sid, "summary": "A lesson.", "minutes": 12,
		"new_words": []map[string]any{
			{"word": "猫", "reading": "ねこ", "meaning": "cat"},
			{"word": "犬", "reading": "いぬ", "meaning": "dog"}},
		"reviews": []map[string]any{}})

	got, text := call(t, cs, "get_progress", map[string]any{"days": 7})
	rng := sub(t, got, "range")
	if rng["from"] == "" || rng["to"] == "" || rng["from"] == rng["to"] {
		t.Errorf("range: %v", rng)
	}
	pr := sub(t, got, "practice")
	if pr["sessions"] != 1.0 || pr["minutes"] != 12.0 || pr["days_practised"] != 1.0 {
		t.Errorf("practice: %v", pr)
	}
	if s := sub(t, pr, "streak"); s["current"] != 1.0 || s["practiced_today"] != true {
		t.Errorf("streak: %v", s)
	}
	voc := sub(t, got, "vocabulary")
	if voc["total"] != 2.0 || voc["added_in_range"] != 2.0 {
		t.Errorf("vocabulary: %v", voc)
	}
	if rv := sub(t, got, "reviews"); rv["count"] != 0.0 {
		t.Errorf("reviews: %v", rv)
	}
	if c := sub(t, got, "course"); c["week"] != 1.0 || c["words_added"] != 2.0 {
		t.Errorf("course: %v", c)
	}
	if text == "" {
		t.Error("no text content")
	}

	// A review of a word taught in an earlier lesson is counted once it is recorded.
	st2, _ := call(t, cs, "start_session", map[string]any{})
	if st2["resumed"] == true {
		t.Fatalf("the ended lesson was resumed: %v", st2)
	}
	call(t, cs, "record_reviews", map[string]any{"session_id": st2["session_id"], "reviews": []map[string]any{
		{"word": "猫", "result": "recalled"}, {"word": "犬", "result": "failed"}}})
	after, _ := call(t, cs, "get_progress", map[string]any{"days": 7})
	if rv := sub(t, after, "reviews"); rv["count"] != 2.0 || rv["pass_rate"] != 0.5 {
		t.Errorf("reviews after grading two words: %v", rv)
	}
}

func TestGetProgressRejectsBadDays(t *testing.T) {
	h := start(t)
	cs := h.client(t, h.toks[auth.LabelConnector])
	for _, tc := range []struct {
		name string
		days int
	}{{"6", 6}, {"366", 366}, {"negative", -1}} {
		t.Run(tc.name, func(t *testing.T) {
			if msg := callFail(t, cs, "get_progress", map[string]any{"days": tc.days}); !strings.Contains(msg, "days") {
				t.Errorf("error %q does not mention days", msg)
			}
		})
	}
	for _, d := range []int{7, 365} {
		if got, _ := call(t, cs, "get_progress", map[string]any{"days": d}); got["range"] == nil {
			t.Errorf("days %d: %v", d, got)
		}
	}
}

// browser is an HTTP client that keeps cookies and does not follow redirects.
func (h *harness) browser(t *testing.T) *http.Client {
	t.Helper()
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	return &http.Client{Jar: jar, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// reply is a response read to the end, so no body is left open.
type reply struct {
	*http.Response
	body string
}

func (h *harness) do(t *testing.T, c *http.Client, method, path string, form url.Values) reply {
	t.Helper()
	var body io.Reader
	if form != nil {
		body = strings.NewReader(form.Encode())
	}
	req, err := http.NewRequestWithContext(context.Background(), method, h.url+path, body)
	if err != nil {
		t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	res, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = res.Body.Close() }()
	b, _ := io.ReadAll(res.Body)
	return reply{Response: res, body: string(b)}
}

func (h *harness) get(t *testing.T, c *http.Client, path string) reply {
	t.Helper()
	return h.do(t, c, http.MethodGet, path, nil)
}

func (h *harness) login(t *testing.T, c *http.Client, token string) reply {
	t.Helper()
	return h.do(t, c, http.MethodPost, "/app/login", url.Values{"token": {token}})
}

func TestDashboardEndToEnd(t *testing.T) {
	h := start(t)
	cs := h.client(t, h.toks[auth.LabelConnector])
	call(t, cs, "set_course_plan", plan(false))
	st, _ := call(t, cs, "start_session", map[string]any{})
	call(t, cs, "end_session", map[string]any{"session_id": st["session_id"], "summary": "Dashboard lesson.", "minutes": 9,
		"new_words": []map[string]any{{"word": "水", "reading": "みず", "meaning": "water"}}})

	t.Run("pages without a cookie redirect to login", func(t *testing.T) {
		c := h.browser(t)
		for _, p := range []string{"/app", "/app/words", "/app/mistakes", "/app/plan", "/app/sessions"} {
			res := h.get(t, c, p)
			if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/app/login" {
				t.Errorf("%s: %d %q", p, res.StatusCode, res.Header.Get("Location"))
			}
		}
	})

	t.Run("the connector token is refused", func(t *testing.T) {
		c := h.browser(t)
		res := h.login(t, c, h.toks[auth.LabelConnector])
		if res.StatusCode != http.StatusUnauthorized || len(res.Cookies()) != 0 {
			t.Errorf("connector token login: %d, %d cookies", res.StatusCode, len(res.Cookies()))
		}
		if res := h.get(t, c, "/app"); res.StatusCode != http.StatusSeeOther {
			t.Errorf("still signed out, got %d", res.StatusCode)
		}
	})

	t.Run("an unknown token is refused", func(t *testing.T) {
		if res := h.login(t, h.browser(t), "not-a-token"); res.StatusCode != http.StatusUnauthorized {
			t.Errorf("status %d", res.StatusCode)
		}
	})

	t.Run("the dashboard token signs in and shows streak and course", func(t *testing.T) {
		c := h.browser(t)
		res := h.login(t, c, h.toks[auth.LabelDashboard])
		if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/app" {
			t.Fatalf("login: %d %q", res.StatusCode, res.Header.Get("Location"))
		}
		var cookie *http.Cookie
		for _, ck := range res.Cookies() {
			if ck.Name == "kioku_session" {
				cookie = ck
			}
		}
		if cookie == nil || !cookie.HttpOnly || cookie.Path != "/app" || cookie.SameSite != http.SameSiteLaxMode {
			t.Fatalf("session cookie: %+v", cookie)
		}
		res = h.get(t, c, "/app")
		body := res.body
		if res.StatusCode != http.StatusOK {
			t.Fatalf("/app: %d", res.StatusCode)
		}
		for _, want := range []string{"Aranya", "practised today", "Week 1 of 3: introduce yourself", "1 of 20 words",
			"Dashboard lesson."} {
			if !strings.Contains(body, want) {
				t.Errorf("/app lacks %q", want)
			}
		}
		if res.Header.Get("Content-Security-Policy") == "" || res.Header.Get("Cache-Control") != "no-store" {
			t.Errorf("security headers: %v", res.Header)
		}
		for path, want := range map[string]string{"/app/words": "水", "/app/plan": "order at a cafe", "/app/sessions": "Dashboard lesson."} {
			if r := h.get(t, c, path); r.StatusCode != http.StatusOK || !strings.Contains(r.body, want) {
				t.Errorf("%s: %d, lacks %q", path, r.StatusCode, want)
			}
		}
	})

	t.Run("a forged cookie is not a session", func(t *testing.T) {
		c := h.browser(t)
		u, _ := url.Parse(h.url + "/app")
		c.Jar.SetCookies(u, []*http.Cookie{{Name: "kioku_session", Value: "AAAA.BBBB", Path: "/app"}})
		if res := h.get(t, c, "/app"); res.StatusCode != http.StatusSeeOther {
			t.Errorf("forged cookie: %d", res.StatusCode)
		}
	})

	t.Run("logout clears the session", func(t *testing.T) {
		c := h.browser(t)
		h.login(t, c, h.toks[auth.LabelDashboard])
		res := h.do(t, c, http.MethodPost, "/app/logout", url.Values{})
		if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/app/login" {
			t.Errorf("logout: %d %q", res.StatusCode, res.Header.Get("Location"))
		}
	})
}
