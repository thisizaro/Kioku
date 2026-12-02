package mcpserver

import (
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// runes() measures trimmed text, so the tools must store trimmed text: padding (U+3000 here)
// must not slip past the 200-character limits into start_session's output.
func TestProbe_PaddingIsTrimmed(t *testing.T) {
	pad := strings.Repeat("　", 5000)
	cs, clk, _, _ := lessonServer(t)
	callTool(t, cs, "add_words", map[string]any{"words": []map[string]any{{"word": "鍵", "reading": "かぎ", "meaning": "key",
		"example_ja": pad + "鍵がない。" + pad, "tags": []string{"home" + pad}}}})
	clk.add(10 * time.Minute)
	callTool(t, cs, "end_session", map[string]any{"summary": "s", "next_plan": "p" + pad, "good_sentences": []string{"はい。" + pad}})
	clk.add(24 * time.Hour)
	st, _ := callTool(t, cs, "start_session", map[string]any{})
	items := st["reviews"].(map[string]any)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["example_ja"] != "鍵がない。" {
		t.Errorf("items %v", items)
	}
	ls := st["last_session"].(map[string]any)
	if g := ls["good_sentences"].([]any)[0].(string); g != "はい。" || ls["next_plan"] != "p" {
		t.Errorf("last session: %d characters, %v", utf8.RuneCountInString(g), ls["next_plan"])
	}
}
