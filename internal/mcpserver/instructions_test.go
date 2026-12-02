package mcpserver

import (
	"context"
	"encoding/json"
	"regexp"
	"strings"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestInstructionsAreShort(t *testing.T) {
	if n := len(strings.Fields(instructions)); n > 900 || n < 200 {
		t.Errorf("%d words; ARCHITECTURE 10 asks for under about 900", n)
	}
}

// The instructions must name only tools that exist, or Claude calls tools that fail.
func TestInstructionsNameOnlyRealTools(t *testing.T) {
	cs, _, _, _ := lessonServer(t)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	real := map[string]bool{}
	for _, tool := range res.Tools {
		real[tool.Name] = true
	}
	named := regexp.MustCompile("`([a-z]+_[a-z_]+)`").FindAllStringSubmatch(instructions, -1)
	if len(named) < 3 {
		t.Fatalf("found only %d tool names", len(named))
	}
	fields := map[string]bool{"new_words": true, "next_plan": true, "good_sentences": true, "longest_japanese_stretch_min": true,
		"english_switches": true, "recognition_voice": true, "known_pattern_keys": true, "correct_use": true, "profile_updates": true, "teaching_notes_append": true, "teaching_notes_replace": true, "onboarding_needed": true, "unit_completed": true, "replace_existing": true}
	for _, m := range named {
		if !real[m[1]] && !fields[m[1]] {
			t.Errorf("instructions name %q, which is not a tool or a known field", m[1])
		}
	}
	for _, want := range []string{"set_course_plan", "get_progress", "unit_completed", "replace_existing"} {
		if !strings.Contains(instructions, want) {
			t.Errorf("instructions do not mention %s", want)
		}
	}
}

func TestInitializeSendsTheInstructions(t *testing.T) {
	cs, _, _, _ := lessonServer(t)
	if got := cs.InitializeResult().Instructions; got != instructions || !strings.HasPrefix(got, "# Kioku") {
		t.Errorf("instructions not sent: %.60q", got)
	}
}

// The tool contract: names, descriptions, annotations and schemas. Update only on purpose.
func TestToolContractGolden(t *testing.T) {
	cs, _, _, _ := lessonServer(t)
	res, err := cs.ListTools(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.MarshalIndent(res.Tools, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	golden(t, "tools.golden.json", string(b)+"\n")
	_ = mcp.Tool{}
}
