package mcpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thisizaro/kioku/internal/app"
	"github.com/thisizaro/kioku/internal/auth"
	"github.com/thisizaro/kioku/internal/srs"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

type movingClock struct {
	mu sync.Mutex
	t  time.Time
}

func (c *movingClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *movingClock) add(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// lessonServer serves the tools over HTTP for one learner, as the real server does.
func lessonServer(t *testing.T) (*mcp.ClientSession, *movingClock, store.DB, uuid.UUID) {
	t.Helper()
	db := memstore.New()
	u := storetest.NewUser("Aranya")
	ctx := context.Background()
	if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		return tx.CreateProfile(ctx, u.ID)
	}); err != nil {
		t.Fatal(err)
	}
	clk := &movingClock{t: time.Date(2026, 12, 9, 14, 30, 0, 0, time.UTC)} // 20:00 IST
	s := New("test", clk, discard(), WithLessons(app.NewLessons(db, clk, srs.NewScheduler())))
	h := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, &mcp.StreamableHTTPOptions{Stateless: true, JSONResponse: true})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.ServeHTTP(w, r.WithContext(auth.WithUser(r.Context(), u.ID)))
	}))
	t.Cleanup(srv.Close)
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(ctx,
		&mcp.StreamableClientTransport{Endpoint: srv.URL, DisableStandaloneSSE: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cs.Close() })
	return cs, clk, db, u.ID
}

func callTool(t *testing.T, cs *mcp.ClientSession, name string, args any) (map[string]any, string) {
	t.Helper()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: name, Arguments: args})
	if err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	text := res.Content[0].(*mcp.TextContent).Text
	if res.IsError {
		return nil, text
	}
	b, _ := json.Marshal(res.StructuredContent)
	var out map[string]any
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out, text
}

func TestToolList(t *testing.T) {
	cs, _, _, _ := lessonServer(t)
	tools, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, tool := range tools.Tools {
		names = append(names, tool.Name)
		if tool.Annotations == nil || tool.Annotations.DestructiveHint == nil || *tool.Annotations.DestructiveHint {
			t.Errorf("%s: not marked non-destructive", tool.Name)
		}
	}
	if strings.Join(names, ",") != "add_words,end_session,get_progress,log_mistakes,ping,record_reviews,search_words,set_course_plan,start_session,update_profile" {
		t.Errorf("tools %v", names)
	}
}

func TestALessonThroughTheTools(t *testing.T) {
	cs, clk, _, _ := lessonServer(t)
	start, text := callTool(t, cs, "start_session", map[string]any{"mode": "voice"})
	sid, _ := start["session_id"].(string)
	if start["resumed"] != false || sid == "" || !strings.Contains(text, "Lesson 1") {
		t.Fatalf("%v\n%s", start, text)
	}
	added, text := callTool(t, cs, "add_words", map[string]any{"session_id": sid, "words": []map[string]any{
		{"word": "「探す。」", "reading": "さがす", "meaning": "to look for", "tags": []string{"verb"}},
		{"word": "便利", "reading": "べんり", "meaning": "convenient"},
	}})
	if n := len(added["added"].([]any)); n != 2 || !strings.Contains(text, "2026-12-10") {
		t.Fatalf("%v\n%s", added, text)
	}
	if _, text = callTool(t, cs, "end_session", map[string]any{"session_id": sid, "summary": "Two new words.", "minutes": 12}); !strings.Contains(text, "12 minutes") {
		t.Errorf("end: %s", text)
	}
	clk.add(24 * time.Hour)
	start, text = callTool(t, cs, "start_session", map[string]any{})
	if !strings.Contains(text, "探す(さがす)") || start["last_session"] == nil {
		t.Fatalf("next day: %s", text)
	}
	// The learner can trust the memory: the last save is named, in local time, with its counts.
	ls := start["last_session"].(map[string]any)
	lsSaved, _ := ls["saved"].(map[string]any)
	if at, _ := ls["saved_at"].(string); !strings.HasSuffix(at, "+05:30") || lsSaved["words_added"] != float64(2) || !strings.Contains(text, "Last saved: ") || !strings.Contains(text, "(2 new words, 0 reviews, 0 mistakes)") {
		t.Errorf("saved %v %v\n%s", ls["saved_at"], lsSaved, text)
	}
	rec, text := callTool(t, cs, "record_reviews", map[string]any{"reviews": []map[string]any{
		{"word": "探す", "result": "recalled"}, {"word": "探す", "result": "failed"}, {"word": "未知", "result": "failed"},
	}})
	if len(rec["recorded"].([]any)) != 1 || len(rec["duplicates"].([]any)) != 1 || len(rec["unknown"].([]any)) != 1 || !strings.Contains(text, "未知") {
		t.Errorf("%v\n%s", rec, text)
	}
	found, text := callTool(t, cs, "search_words", map[string]any{"query": "sagasu"})
	if found["total_words"] != 2.0 || len(found["results"].([]any)) != 1 || !strings.Contains(text, "探す") {
		t.Errorf("%v\n%s", found, text)
	}
	clk.add(10 * time.Minute) // a real lesson: 10 minutes makes it a practice day
	ended, text := callTool(t, cs, "end_session", map[string]any{"summary": "Reviewed.", "reviews": []map[string]any{{"word": "便利", "result": "recalled"}},
		"good_sentences": []string{"鍵を探す。"}, "english_switches": 0})
	saved := ended["saved"].(map[string]any)
	if saved["reviews"] != 1.0 || ended["streak"].(map[string]any)["current"] != 2.0 || !strings.Contains(text, "Streak 2") {
		t.Errorf("%v\n%s", ended, text)
	}
}

func TestToolInputLimits(t *testing.T) {
	cs, _, _, _ := lessonServer(t)
	long := func(n int) string { return strings.Repeat("あ", n) }
	word := func(w, r, m string) map[string]any { return map[string]any{"word": w, "reading": r, "meaning": m} }
	many := func(n int, item any) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = item
		}
		return out
	}
	for _, c := range []struct {
		tool string
		args map[string]any
		ok   bool
	}{
		{"add_words", map[string]any{"words": []any{word(long(40), "あ", "m")}}, true},
		{"add_words", map[string]any{"words": []any{word(long(41), "あ", "m")}}, false},
		{"add_words", map[string]any{"words": []any{word("a", long(61), "m")}}, false},
		{"add_words", map[string]any{"words": []any{word("a", "a", strings.Repeat("m", 121))}}, false},
		{"add_words", map[string]any{"words": []any{}}, false},
		{"add_words", map[string]any{"words": many(31, word("a", "a", "m"))}, false},
		{"add_words", map[string]any{"words": []any{map[string]any{"word": "a", "reading": "a", "meaning": "m", "tags": many(6, "t")}}}, false},
		{"record_reviews", map[string]any{"reviews": []any{map[string]any{"word": "a", "result": "easy"}}}, false},
		{"record_reviews", map[string]any{"reviews": many(31, map[string]any{"word": "a", "result": "failed"})}, false},
		{"search_words", map[string]any{"query": long(60)}, true},
		{"search_words", map[string]any{"query": long(61)}, false},
		{"search_words", map[string]any{"query": "a", "limit": 21}, false},
		{"start_session", map[string]any{"max_reviews": 31}, false},
		{"start_session", map[string]any{"mode": "telepathy"}, false},
		{"end_session", map[string]any{"summary": long(600)}, true},
		{"end_session", map[string]any{"summary": long(601)}, false},
		{"end_session", map[string]any{"summary": "a", "good_sentences": many(6, "s")}, false},
		{"end_session", map[string]any{"summary": "a", "next_plan": long(301)}, false},
		{"end_session", map[string]any{"summary": "a", "longest_japanese_stretch_min": 241.0}, false},
		{"end_session", map[string]any{"summary": "a", "english_switches": -1}, false},
		{"end_session", map[string]any{"summary": "a", "session_id": "not-a-session"}, false},
		{"end_session", map[string]any{"summary": "a", "mistakes": []any{map[string]any{"pattern_key": "particle-ni-vs-de", "category": "particle", "description": "d"}}}, true},
		{"end_session", map[string]any{"summary": "a", "mistakes": []any{map[string]any{"pattern_key": "Not Kebab", "category": "particle"}}}, false},
		{"log_mistakes", map[string]any{"items": []any{map[string]any{"pattern_key": "a-b", "category": "grammar"}}}, false},
		{"log_mistakes", map[string]any{"items": []any{map[string]any{"pattern_key": "a-b", "category": "other", "kind": "slip"}}}, false},
		{"log_mistakes", map[string]any{"items": []any{}}, false},
		{"log_mistakes", map[string]any{"items": []any{map[string]any{"pattern_key": "a-b", "category": "other", "description": "d"}}}, true},
		{"add_words", map[string]any{"words": []any{map[string]any{"word": "a", "reading": "a", "meaning": "m", "example_ja": long(201)}}}, false},
		{"add_words", map[string]any{"words": []any{map[string]any{"word": "a", "reading": "a", "meaning": "m", "example_en": long(201)}}}, false},
		{"add_words", map[string]any{"words": []any{map[string]any{"word": "a", "reading": "a", "meaning": "m", "tags": []string{long(31)}}}}, false},
		{"add_words", map[string]any{"words": []any{map[string]any{"word": "a", "reading": "a", "meaning": "m", "part_of_speech": "verbish"}}}, false},
		{"add_words", map[string]any{"words": []any{map[string]any{"word": "a", "reading": "a", "meaning": "m", "example_ja": "x" + strings.Repeat(" ", 5000)}}}, true},
		{"record_reviews", map[string]any{"reviews": []any{map[string]any{"word": "a", "result": "failed", "mode": "flashcard"}}}, false},
		{"record_reviews", map[string]any{"reviews": []any{map[string]any{"word": "a", "result": "failed", "note": long(201)}}}, false},
		{"record_reviews", map[string]any{"reviews": []any{map[string]any{"word": "a", "result": "failed", "answer": long(201)}}}, false},
		{"record_reviews", map[string]any{"reviews": []any{map[string]any{"word": "a", "result": "failed", "answer": long(200)}}}, true},
		{"record_reviews", map[string]any{"reviews": []any{map[string]any{"word": long(41), "result": "failed"}}}, false},
		{"end_session", map[string]any{"summary": "a", "minutes": 0}, false},
		{"end_session", map[string]any{"summary": "a", "minutes": 241}, false},
		{"end_session", map[string]any{"summary": "a", "mode": "telepathy"}, false},
		{"end_session", map[string]any{"summary": "a", "good_sentences": []string{long(201)}}, false},
		{"end_session", map[string]any{"summary": "a", "new_words": []any{word(long(41), "a", "m")}}, false},
		{"end_session", map[string]any{"summary": "a", "reviews": []any{map[string]any{"word": "a", "result": "easy"}}}, false},
		{"end_session", map[string]any{"summary": "   "}, false},
		{"search_words", map[string]any{"query": "   "}, false},
		{"set_course_plan", map[string]any{"title": "3 months", "goal": "basic conversation", "units": []any{map[string]any{"week": 1, "situation": "introduce yourself", "grammar_points": []string{"は"}, "can_do": "I can introduce myself.", "checkpoint": "a self-introduction"}}}, true},
		{"set_course_plan", map[string]any{"title": "3 months", "goal": "basic conversation", "units": []any{map[string]any{"week": 1, "situation": "introduce yourself", "grammar_points": []string{"は"}, "can_do": "I can introduce myself.", "checkpoint": "a self-introduction"}}}, false}, // a plan exists and replace_existing is false
		{"set_course_plan", map[string]any{"title": "x", "goal": "y", "units": []any{}}, false},
		{"get_progress", map[string]any{}, true},
		{"get_progress", map[string]any{"days": 6}, false},
		{"end_session", map[string]any{"summary": "a", "unit_completed": true}, true},
		{"update_profile", map[string]any{"level": "beginner", "goal": "basic conversation", "timezone": "Asia/Kolkata"}, true},
		{"update_profile", map[string]any{"level": "expert"}, false},
		{"update_profile", map[string]any{"timezone": "Mars/Olympus"}, false},
		{"update_profile", map[string]any{"review_cap_voice": 31}, false},
		{"end_session", map[string]any{"summary": "a", "profile_updates": map[string]any{"interests_add": []string{"Naruto"}}}, true},
		{"end_session", map[string]any{"summary": "a", "profile_updates": map[string]any{"goal_deadline": "soon"}}, false},
	} {
		_, text := callTool(t, cs, c.tool, c.args)
		failed := strings.Contains(text, "must") || strings.Contains(text, "invalid") || strings.Contains(text, "validating") || strings.Contains(text, "no such")
		if failed == c.ok {
			t.Errorf("%s %v: ok %v, got %q", c.tool, c.args, c.ok, text)
		}
	}
}

func TestToolsNeedASignedInUser(t *testing.T) {
	s := New("test", &movingClock{}, discard(), WithLessons(app.NewLessons(memstore.New(), &movingClock{}, srs.NewScheduler())))
	ct, st := mcp.NewInMemoryTransports()
	if _, err := s.Connect(context.Background(), st, nil); err != nil {
		t.Fatal(err)
	}
	cs, err := mcp.NewClient(&mcp.Implementation{Name: "t", Version: "1"}, nil).Connect(context.Background(), ct, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cs.Close() }()
	res, err := cs.CallTool(context.Background(), &mcp.CallToolParams{Name: "start_session", Arguments: map[string]any{}})
	if err != nil || !res.IsError {
		t.Errorf("%+v %v", res, err)
	}
}

// NUL in any text field is a field error, never "internal error" with the lesson lost.
func TestNULIsAFieldError(t *testing.T) {
	cs, _, _, _ := lessonServer(t)
	for _, c := range []struct {
		tool, field string
		args        map[string]any
	}{
		{"end_session", "summary", map[string]any{"summary": "a\x00b"}},
		{"end_session", "next_plan", map[string]any{"summary": "a", "next_plan": "a\x00b"}},
		{"end_session", "good_sentences[0]", map[string]any{"summary": "a", "good_sentences": []string{"a\x00b"}}},
		{"end_session", "new_words[0].meaning", map[string]any{"summary": "a", "new_words": []any{map[string]any{"word": "a", "reading": "a", "meaning": "a\x00b"}}}},
		{"add_words", "words[0].tags[0]", map[string]any{"words": []any{map[string]any{"word": "a", "reading": "a", "meaning": "m", "tags": []string{"a\x00"}}}}},
		{"record_reviews", "reviews[0].note", map[string]any{"reviews": []any{map[string]any{"word": "a", "result": "failed", "note": "a\x00"}}}},
		{"record_reviews", "reviews[0].answer", map[string]any{"reviews": []any{map[string]any{"word": "a", "result": "failed", "answer": "a\x00"}}}},
		{"end_session", "reviews[0].answer", map[string]any{"summary": "a", "reviews": []any{map[string]any{"word": "a", "result": "failed", "answer": "a\x00"}}}},
		{"search_words", "query", map[string]any{"query": "a\x00b"}},
	} {
		if _, text := callTool(t, cs, c.tool, c.args); !strings.HasPrefix(text, c.field+":") {
			t.Errorf("%s %s: %q", c.tool, c.field, text)
		}
	}
}

func TestTextIsStoredTrimmed(t *testing.T) {
	cs, clk, _, _ := lessonServer(t)
	callTool(t, cs, "add_words", map[string]any{"words": []any{map[string]any{"word": "猫", "reading": "ねこ", "meaning": " cat ",
		"example_ja": "猫がいる。" + strings.Repeat(" ", 3000), "tags": []string{" animal\u3000"}}}})
	clk.add(24 * time.Hour)
	start, _ := callTool(t, cs, "start_session", map[string]any{})
	item := start["reviews"].(map[string]any)["items"].([]any)[0].(map[string]any)
	if item["example_ja"] != "猫がいる。" || item["meaning"] != "cat" {
		t.Errorf("%v", item)
	}
}

func TestModeMessage(t *testing.T) {
	cs, _, _, _ := lessonServer(t)
	if _, text := callTool(t, cs, "end_session", map[string]any{"summary": "a", "mode": "x"}); text != "mode: must be text, voice or mixed" {
		t.Errorf("%q", text)
	}
}
