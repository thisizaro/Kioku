package mcpserver

import (
	"encoding/json"
	"flag"
	"os"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/app"
	"github.com/thisizaro/kioku/internal/domain"
)

var update = flag.Bool("update", false, "rewrite golden files")

func golden(t *testing.T, name, got string) {
	t.Helper()
	path := "testdata/" + name
	if *update {
		if err := os.WriteFile(path, []byte(got), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != string(want) {
		t.Errorf("%s differs; run go test -update after checking:\n--- got\n%s\n--- want\n%s", name, got, want)
	}
}

// A learner several weeks in, with everything filled in.
func seededBundle() app.Bundle {
	d := func(m, day int) domain.Date { return domain.Date{Year: 2026 + m/13, Month: 12, Day: day} }
	return app.Bundle{
		SessionID: uuid.MustParse("0b7e1f52-8a53-4f0e-9d51-6f1a3c1f7a01"), Mode: "voice",
		Today: app.Today{Date: d(0, 8), Weekday: "Tue", Time: "21:40", Zone: "IST"},
		Learner: app.Learner{Name: "Aranya", Level: "upper_beginner", Goal: "basic conversation",
			GoalDeadline: domain.Date{Year: 2027, Month: 3, Day: 1}, DaysLeft: 83, Romaji: false, NativeLanguage: "English",
			Interests:     []string{"Black Clover (Asta)", "Naruto", "Attack on Titan", "Dr. Stone", "coding", "internship in Bhubaneswar"},
			Quirks:        []string{`"Asta" is transcribed as "ashita"`, "Japanese sometimes arrives in Devanagari script"},
			TeachingNotes: "Mostly Japanese, but keep questions short; gloss each new word. Max one new word per question."},
		Streak: domain.Streak{Current: 6, Longest: 9},
		LastSession: &app.LastSession{Date: d(0, 7), DaysAgo: 1,
			Summary:  "Talked about Naruto; struggled with を vs が with 好き.",
			NextPlan: "Practise 好き/嫌い with reasons.", GoodSentences: []string{"ナルトが好きです。", "毎日コードを書きます。"},
			LongestJPStretchMin: 3.5, EnglishSwitches: 4},
		LastSaved: &app.SavedLesson{At: time.Date(2026, 12, 7, 21, 15, 0, 0, time.FixedZone("IST", 5*3600+1800)), Words: 3, Reviews: 5, Mistakes: 1},
		Reviews: app.DueReviews{DueTotal: 12, Items: []app.ReviewItem{
			{Word: "探す", Reading: "さがす", Meaning: "to look for", SuggestedMode: "production", LastResult: "failed", Lapses: 1},
			{Word: "便利", Reading: "べんり", Meaning: "convenient", SuggestedMode: "woven"},
			{Word: "毎日", Reading: "まいにち", Meaning: "every day", SuggestedMode: "woven"},
			{Word: "好き", Reading: "すき", Meaning: "liked", SuggestedMode: "production"},
			{Word: "嫌い", Reading: "きらい", Meaning: "disliked", SuggestedMode: "production"},
			{Word: "理由", Reading: "りゆう", Meaning: "reason", SuggestedMode: "production"},
			{Word: "仕事", Reading: "しごと", Meaning: "work, job", SuggestedMode: "production"},
			{Word: "書く", Reading: "かく", Meaning: "to write", SuggestedMode: "production"},
		}},
		Stats: app.BundleStats{WordsTotal: 64, WordsMature: 11, SessionsTotal: 22, MinutesLast7d: 140},
	}
}

func TestStartTextGolden(t *testing.T) {
	text := StartText(seededBundle())
	golden(t, "start_session.golden.txt", text)
	if n := utf8.RuneCountInString(text); n > 1500 {
		t.Errorf("%d characters, NFR-7 allows about 1500", n)
	}
}

func TestStartTextNewLearner(t *testing.T) {
	b := app.Bundle{Mode: "text", OnboardingNeeded: true, Today: app.Today{Date: domain.Date{Year: 2026, Month: 12, Day: 9}, Weekday: "Wed", Time: "08:00", Zone: "IST"},
		Learner: app.Learner{Name: "New", Romaji: true}, Reviews: app.DueReviews{Items: []app.ReviewItem{}}}
	golden(t, "start_session_new.golden.txt", StartText(b))
}

// Lines from the learner's own data must not break the layout.
func TestStartTextKeepsOneLinePerField(t *testing.T) {
	b := seededBundle()
	b.LastSession.Summary = "line one\nline two\r\nthree"
	b.Learner.TeachingNotes = strings.Repeat("長", 3000)
	text := StartText(b)
	for _, line := range strings.Split(text, "\n") {
		if strings.HasPrefix(line, "line two") || strings.HasPrefix(line, "three") {
			t.Errorf("a newline in learner text started a line: %q", line)
		}
	}
	if n := utf8.RuneCountInString(text); n > 2500 {
		t.Errorf("long teaching notes are not shortened: %d characters", n)
	}
}

func TestStartTextShowsTheCourse(t *testing.T) {
	b := app.Bundle{Course: &app.CourseUnit{Week: 3, TotalWeeks: 12, Situation: "daily routine", CanDo: "I can describe my day.",
		Checkpoint: "Describe yesterday.", WordsAdded: 7, WordsTarget: 20, Pace: "behind", WeeksBehind: 1}}
	text := StartText(b)
	for _, want := range []string{"Course week 3 of 12 (1 week behind): daily routine. Words 7 of 20.", "Can-do: I can describe my day.", "Checkpoint: Describe yesterday."} {
		if !strings.Contains(text, want) {
			t.Errorf("missing %q in\n%s", want, text)
		}
	}
	b.Course = nil
	if strings.Contains(StartText(b), "Course") {
		t.Error("a course line without a plan")
	}
}

// The grading warning appears only when the bundle has one.
func TestStartTextGradingWarning(t *testing.T) {
	const warn = "Grading check: 96% of reviews in 14 days were recalled without help; grade strictly."
	b := seededBundle()
	if text := StartText(b); strings.Contains(text, "Grading check") {
		t.Errorf("a warning without one in the bundle:\n%s", text)
	}
	if got := startOut(b).GradingWarning; got != "" {
		t.Errorf("structured warning %q", got)
	}
	b.GradingWarning = warn
	if text := StartText(b); !strings.Contains(text, "\n"+warn+"\n") {
		t.Errorf("want %q in:\n%s", warn, text)
	}
	if got := startOut(b).GradingWarning; got != warn {
		t.Errorf("structured warning %q", got)
	}
	raw, err := json.Marshal(startOut(seededBundle()))
	if err != nil || strings.Contains(string(raw), "grading_warning") {
		t.Errorf("an empty warning must be omitted: %s %v", raw, err)
	}
}

// The save line is what lets the learner trust the memory, so it says plainly when a lesson
// saved nothing and never invents a count.
func TestStartTextSavedLine(t *testing.T) {
	ist := time.FixedZone("IST", 5*3600+1800)
	at := time.Date(2026, 12, 7, 21, 15, 0, 0, ist)
	for name, tt := range map[string]struct {
		saved *app.SavedLesson
		want  string
	}{
		"counts":      {&app.SavedLesson{At: at, Words: 1, Reviews: 2, Mistakes: 1}, "Last saved: Mon 2026-12-07 21:15 IST (1 new word, 2 reviews, 1 mistake)."},
		"nothing":     {&app.SavedLesson{At: at}, "Last saved: Mon 2026-12-07 21:15 IST (nothing was saved)."},
		"first":       {nil, ""},
		"other zones": {&app.SavedLesson{At: at.UTC().In(time.FixedZone("CET", 3600)), Words: 2}, "Last saved: Mon 2026-12-07 16:45 CET (2 new words, 0 reviews, 0 mistakes)."},
	} {
		t.Run(name, func(t *testing.T) {
			b := seededBundle()
			b.LastSaved = tt.saved
			text := StartText(b)
			if tt.want == "" && strings.Contains(text, "Last saved") || tt.want != "" && !strings.Contains(text, "\n"+tt.want+"\n") {
				t.Errorf("want %q in:\n%s", tt.want, text)
			}
		})
	}
}

// The evidence warning appears only when the bundle has one.
func TestStartTextEvidenceWarning(t *testing.T) {
	const warn = "Evidence check: only 30% of reviews in 14 days included the learner's answer; send answer with every review."
	b := seededBundle()
	if text := StartText(b); strings.Contains(text, "Evidence check") || startOut(b).EvidenceWarning != "" {
		t.Errorf("a warning without one in the bundle:\n%s", text)
	}
	b.EvidenceWarning = warn
	if text := StartText(b); !strings.Contains(text, "\n"+warn+"\n") {
		t.Errorf("want %q in:\n%s", warn, text)
	}
	if got := startOut(b).EvidenceWarning; got != warn {
		t.Errorf("structured warning %q", got)
	}
}
