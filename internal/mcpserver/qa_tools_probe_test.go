package mcpserver

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/store"
)

// Every limit of ARCHITECTURE 8.2 and 8.7 at the edge and one past it, in runes, on Validate.
func TestProbe_LimitsAtAndPastTheEdge(t *testing.T) {
	r := func(n int) string { return strings.Repeat("語", n) }
	ip := func(n int) *int { return &n }
	fp := func(f float64) *float64 { return &f }
	w := func(mod func(*WordIn)) WordIn {
		x := WordIn{Word: "探す", Reading: "さがす", Meaning: "to look for"}
		mod(&x)
		return x
	}
	rv := func(mod func(*ReviewIn)) ReviewIn {
		x := ReviewIn{Word: "探す", Result: "recalled"}
		mod(&x)
		return x
	}
	words := func(n int) []WordIn {
		out := make([]WordIn, n)
		for i := range out {
			out[i] = w(func(*WordIn) {})
		}
		return out
	}
	revs := func(n int) []ReviewIn {
		out := make([]ReviewIn, n)
		for i := range out {
			out[i] = rv(func(*ReviewIn) {})
		}
		return out
	}
	tags := func(n int) []string { return strings.Split(strings.Repeat("t,", n)[:2*n-1], ",") }
	for _, c := range []struct {
		name  string
		in    input
		field string // "" means valid
	}{
		{"example_ja 200", AddWordsIn{Words: []WordIn{w(func(x *WordIn) { x.ExampleJA = r(200) })}}, ""},
		{"example_ja 201", AddWordsIn{Words: []WordIn{w(func(x *WordIn) { x.ExampleJA = r(201) })}}, "words[0].example_ja"},
		{"example_en 200", AddWordsIn{Words: []WordIn{w(func(x *WordIn) { x.ExampleEN = strings.Repeat("e", 200) })}}, ""},
		{"example_en 201", AddWordsIn{Words: []WordIn{w(func(x *WordIn) { x.ExampleEN = strings.Repeat("e", 201) })}}, "words[0].example_en"},
		{"reading 60", AddWordsIn{Words: []WordIn{w(func(x *WordIn) { x.Reading = strings.Repeat("あ", 60) })}}, ""},
		{"meaning 120", AddWordsIn{Words: []WordIn{w(func(x *WordIn) { x.Meaning = strings.Repeat("m", 120) })}}, ""},
		{"empty meaning", AddWordsIn{Words: []WordIn{w(func(x *WordIn) { x.Meaning = " " })}}, "words[0].meaning"},
		{"tag 30", AddWordsIn{Words: []WordIn{w(func(x *WordIn) { x.Tags = []string{r(30)} })}}, ""},
		{"tag 31", AddWordsIn{Words: []WordIn{w(func(x *WordIn) { x.Tags = []string{r(31)} })}}, "words[0].tags[0]"},
		{"empty tag", AddWordsIn{Words: []WordIn{w(func(x *WordIn) { x.Tags = []string{"a", ""} })}}, "words[0].tags[1]"},
		{"5 tags", AddWordsIn{Words: []WordIn{w(func(x *WordIn) { x.Tags = tags(5) })}}, ""},
		{"bad pos", AddWordsIn{Words: []WordIn{w(func(x *WordIn) { x.PartOfSpeech = "Verb" })}}, "words[0].part_of_speech"},
		{"30 words", AddWordsIn{Words: words(30)}, ""},
		{"second word bad", AddWordsIn{Words: []WordIn{w(func(*WordIn) {}), w(func(x *WordIn) { x.Word = r(41) })}}, "words[1].word"},
		{"review word 40", RecordIn{Reviews: []ReviewIn{rv(func(x *ReviewIn) { x.Word = r(40) })}}, ""},
		{"review word 41", RecordIn{Reviews: []ReviewIn{rv(func(x *ReviewIn) { x.Word = r(41) })}}, "reviews[0].word"},
		{"review word blank", RecordIn{Reviews: []ReviewIn{rv(func(x *ReviewIn) { x.Word = "  " })}}, "reviews[0].word"},
		{"note 200", RecordIn{Reviews: []ReviewIn{rv(func(x *ReviewIn) { x.Note = r(200) })}}, ""},
		{"note 201", RecordIn{Reviews: []ReviewIn{rv(func(x *ReviewIn) { x.Note = r(201) })}}, "reviews[0].note"},
		{"review mode bad", RecordIn{Reviews: []ReviewIn{rv(func(x *ReviewIn) { x.Mode = "recognition" })}}, "reviews[0].mode"},
		{"review mode woven", RecordIn{Reviews: []ReviewIn{rv(func(x *ReviewIn) { x.Mode = "woven" })}}, ""},
		{"30 reviews", RecordIn{Reviews: revs(30)}, ""},
		{"no reviews", RecordIn{}, "reviews"},
		{"max_reviews -1", StartIn{MaxReviews: ip(-1)}, "max_reviews"},
		{"max_reviews 0", StartIn{MaxReviews: ip(0)}, ""},
		{"max_reviews 30", StartIn{MaxReviews: ip(30)}, ""},
		{"start mixed", StartIn{Mode: "mixed"}, "mode"},
		{"limit -1", SearchIn{Query: "a", Limit: -1}, "limit"},
		{"limit 0 default", SearchIn{Query: "a"}, ""},
		{"limit 20", SearchIn{Query: "a", Limit: 20}, ""},
		{"blank query", SearchIn{Query: "  "}, "query"},
		{"minutes 0", EndIn{Summary: "s", Minutes: ip(0)}, "minutes"},
		{"minutes 1", EndIn{Summary: "s", Minutes: ip(1)}, ""},
		{"minutes 240", EndIn{Summary: "s", Minutes: ip(240)}, ""},
		{"minutes 241", EndIn{Summary: "s", Minutes: ip(241)}, "minutes"},
		{"stretch 0", EndIn{Summary: "s", LongestJapaneseStretchMin: fp(0)}, ""},
		{"stretch 240", EndIn{Summary: "s", LongestJapaneseStretchMin: fp(240)}, ""},
		{"stretch -0.1", EndIn{Summary: "s", LongestJapaneseStretchMin: fp(-0.1)}, "longest_japanese_stretch_min"},
		{"switches 1000", EndIn{Summary: "s", EnglishSwitches: ip(1000)}, ""},
		{"switches 1001", EndIn{Summary: "s", EnglishSwitches: ip(1001)}, "english_switches"},
		{"sentence 200", EndIn{Summary: "s", GoodSentences: []string{r(200)}}, ""},
		{"sentence 201", EndIn{Summary: "s", GoodSentences: []string{r(201)}}, "good_sentences[0]"},
		{"sentence blank", EndIn{Summary: "s", GoodSentences: []string{" "}}, "good_sentences[0]"},
		{"5 sentences", EndIn{Summary: "s", GoodSentences: tags(5)}, ""},
		{"next_plan 300", EndIn{Summary: "s", NextPlan: r(300)}, ""},
		{"end mixed", EndIn{Summary: "s", Mode: "mixed"}, ""},
		{"end bad mode", EndIn{Summary: "s", Mode: "video"}, "mode"},
		{"blank summary", EndIn{Summary: " 　"}, "summary"},
		{"end 30 words", EndIn{Summary: "s", NewWords: words(30)}, ""},
		{"end 31 words", EndIn{Summary: "s", NewWords: words(31)}, "new_words"},
		{"end bad word", EndIn{Summary: "s", NewWords: []WordIn{w(func(x *WordIn) { x.Reading = "" })}}, "new_words[0].reading"},
		{"end 30 reviews", EndIn{Summary: "s", Reviews: revs(30)}, ""},
		{"end 31 reviews", EndIn{Summary: "s", Reviews: revs(31)}, "reviews"},
		{"end bad review", EndIn{Summary: "s", Reviews: []ReviewIn{rv(func(x *ReviewIn) { x.Result = "easy" })}}, "reviews[0].result"},
	} {
		err := c.in.Validate()
		switch {
		case c.field == "" && err != nil:
			t.Errorf("%s: rejected: %v", c.name, err)
		case c.field != "" && err == nil:
			t.Errorf("%s: accepted", c.name)
		case c.field != "" && !strings.HasPrefix(err.Error(), c.field+": "):
			t.Errorf("%s: wrong field: %v", c.name, err)
		}
	}
}

// DEC-0027 through the tools: a retry without session_id after a started lesson reaches it,
// saves nothing twice and keeps its minutes; past 10 minutes it is a new lesson.
func TestProbe_EndRetryWithoutIDAfterStart(t *testing.T) {
	cs, clk, _, _ := lessonServer(t)
	st, _ := callTool(t, cs, "start_session", map[string]any{})
	clk.add(15 * time.Minute)
	end := map[string]any{"summary": "One word.", "new_words": []map[string]any{{"word": "鍵", "reading": "かぎ", "meaning": "key"}},
		"reviews": []map[string]any{{"word": "鍵", "result": "recalled"}}}
	first, _ := callTool(t, cs, "end_session", end)
	if first["session_id"] != st["session_id"] || first["session"].(map[string]any)["minutes"] != 15.0 {
		t.Fatalf("first end: %v", first)
	}
	clk.add(10 * time.Minute) // exactly at the retry window
	again, _ := callTool(t, cs, "end_session", end)
	saved := again["saved"].(map[string]any)
	if again["session_id"] != st["session_id"] || saved["words_added"] != 0.0 || saved["words_known"] != 1.0 ||
		saved["reviews"] != 0.0 || again["session"].(map[string]any)["minutes"] != 15.0 {
		t.Errorf("retry: %v", again)
	}
	clk.add(time.Second)
	late, _ := callTool(t, cs, "end_session", end)
	if late["session_id"] == st["session_id"] {
		t.Errorf("a retry after the window merged into the old lesson: %v", late)
	}
}

// Every end_session field reaches the store (mapping in tools.go and end.go).
func TestProbe_EndMapsEveryField(t *testing.T) {
	cs, clk, db, uid := lessonServer(t)
	st, _ := callTool(t, cs, "start_session", map[string]any{"mode": "text"})
	clk.add(9 * time.Minute)
	out, text := callTool(t, cs, "end_session", map[string]any{"session_id": st["session_id"], "summary": " Talked. ",
		"next_plan": "More verbs.", "good_sentences": []string{"鍵を探す。"}, "longest_japanese_stretch_min": 3.5,
		"english_switches": 4, "mode": "voice", "minutes": 11,
		"new_words": []map[string]any{{"word": "鍵", "reading": "かぎ", "meaning": "key", "example_ja": "鍵がない。", "part_of_speech": "noun", "tags": []string{"home"}}}})
	if out["due_tomorrow"] != 1.0 || !strings.Contains(text, "Due tomorrow: 1") || !strings.Contains(text, "11 minutes") {
		t.Errorf("out %v\n%s", out, text)
	}
	sid := uuid.MustParse(st["session_id"].(string))
	if err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		s, err := tx.Session(ctx, uid, sid)
		if err != nil {
			return err
		}
		if s.Mode != "voice" || s.Minutes != 11 || s.Status != store.SessionClosed {
			t.Errorf("session %+v", s)
		}
		_, n, err := tx.LastFinishedSession(ctx, uid, uuid.Nil)
		if err != nil {
			return err
		}
		if n.Summary != "Talked." || n.NextPlan != "More verbs." || len(n.GoodSentences) != 1 || n.LongestJPStretchMin != 3.5 || n.EnglishSwitches != 4 {
			t.Errorf("notes %+v", n)
		}
		wc, err := tx.WordCard(ctx, uid, "鍵")
		if err != nil {
			return err
		}
		if wc.Word.ExampleJA != "鍵がない。" || wc.Word.PartOfSpeech != "noun" || len(wc.Word.Tags) != 1 {
			t.Errorf("word %+v", wc.Word)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	// Omitted metrics are never zero: a follow-up call keeps the earlier value (DEC-0039).
	clk.add(time.Minute)
	callTool(t, cs, "end_session", map[string]any{"session_id": st["session_id"], "summary": "Again."})
	_ = db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		_, n, _ := tx.LastFinishedSession(ctx, uid, uuid.Nil)
		if n.EnglishSwitches != 4 || n.Summary != "Again." {
			t.Errorf("follow-up: switches %d, summary %q", n.EnglishSwitches, n.Summary)
		}
		return nil
	})
}
