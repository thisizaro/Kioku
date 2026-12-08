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
		"english_switches": true, "recognition_voice": true, "known_pattern_keys": true, "answer": true, "correct_use": true, "profile_updates": true, "teaching_notes_append": true, "teaching_notes_replace": true, "onboarding_needed": true, "unit_completed": true, "replace_existing": true}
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

// Team decisions for M4: a voice lesson must survive the learner hanging up, so saving happens
// during the lesson in every mode; a beginner is asked about hiragana before anything else.
func TestInstructionsKeepLessonsSafeAndStartBeginnersRight(t *testing.T) {
	flat := strings.Join(strings.Fields(instructions), " ")
	for _, banned := range []string{"keep tool calls to start_session and end_session"} {
		if strings.Contains(flat, banned) {
			t.Errorf("instructions still say %q", banned)
		}
	}
	for _, want := range []string{
		"In every mode, including voice, save during the lesson",
		"Never send a mistake again in `end_session`",
		"Can you read hiragana?",
		"Saved",
		"different days",
		"cannot hear",
		"Each checkpoint reuses grammar and phrases from earlier units",
		"log a pattern only if the error repeats",
		"Once a month, give the same task",
		"save the starter plan below with `set_course_plan` without asking for a deadline",
		"you are too generous",
	} {
		if !strings.Contains(flat, want) {
			t.Errorf("instructions do not say %q", want)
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
