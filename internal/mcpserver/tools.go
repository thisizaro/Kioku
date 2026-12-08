package mcpserver

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"regexp"

	"github.com/google/uuid"
	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/thisizaro/kioku/internal/app"
	"github.com/thisizaro/kioku/internal/auth"
	"github.com/thisizaro/kioku/internal/domain"
)

// ---- inputs (ARCHITECTURE 8.2); limits are runes, because Japanese text is multi-byte ----

// SessionRef names the lesson a call belongs to.
type SessionRef struct {
	SessionID string `json:"session_id,omitempty" jsonschema:"the session_id returned by start_session"`
}

// WordIn is a word Claude taught.
type WordIn struct {
	Word         string   `json:"word" jsonschema:"the word as written, e.g. 探す or コーヒー (1 to 40 chars)"`
	Reading      string   `json:"reading" jsonschema:"kana reading, e.g. さがす (1 to 60 chars)"`
	Meaning      string   `json:"meaning" jsonschema:"short English meaning (1 to 120 chars)"`
	ExampleJA    string   `json:"example_ja,omitempty" jsonschema:"one natural example sentence from the lesson (up to 200 chars)"`
	ExampleEN    string   `json:"example_en,omitempty" jsonschema:"its English translation (up to 200 chars)"`
	PartOfSpeech string   `json:"part_of_speech,omitempty" jsonschema:"noun, verb, i_adj, na_adj, adverb, expression, particle, counter or other"`
	Tags         []string `json:"tags,omitempty" jsonschema:"up to 5 short tags"`
}

// ReviewIn is one graded review.
type ReviewIn struct {
	Word   string `json:"word" jsonschema:"the word as written"`
	Result string `json:"result" jsonschema:"recalled = produced it with no help; recalled_with_hint = got it after a hint; failed = could not produce it"`
	Mode   string `json:"mode,omitempty" jsonschema:"production (default) = you asked how to say it; woven = learner used it unprompted in conversation; recognition_voice = asked the meaning, voice mode only"`
	Note   string `json:"note,omitempty" jsonschema:"optional, up to 200 chars"`
	Answer string `json:"answer,omitempty" jsonschema:"what the learner actually said or wrote, verbatim, up to 200 chars; the evidence for your grade, which the learner can check later"`
}

// MistakeIn is one observation of a recurring error pattern.
type MistakeIn struct {
	PatternKey  string `json:"pattern_key" jsonschema:"stable kebab-case key; reuse keys from start_session known_pattern_keys when the same pattern recurs"`
	Category    string `json:"category" jsonschema:"particle, conjugation, word_choice, register, word_order, pronunciation or other"`
	Kind        string `json:"kind,omitempty" jsonschema:"error (default) or correct_use"`
	Description string `json:"description,omitempty" jsonschema:"required the first time a pattern is logged (up to 200 chars)"`
	Wrong       string `json:"wrong,omitempty" jsonschema:"the learner's actual words (up to 200 chars)"`
	Right       string `json:"right,omitempty" jsonschema:"the correction (up to 200 chars)"`
}

// LogMistakesIn is log_mistakes' input.
type LogMistakesIn struct {
	SessionRef
	Items []MistakeIn `json:"items" jsonschema:"1 to 20 observations"`
}

// ProfileIn changes the learner profile; omitted fields stay as they are (ARCHITECTURE 8.9).
type ProfileIn struct {
	Name                      *string  `json:"name,omitempty" jsonschema:"what to call the learner (1 to 80 chars)"`
	Level                     *string  `json:"level,omitempty" jsonschema:"absolute_beginner, beginner, upper_beginner, lower_intermediate or intermediate"`
	Goal                      *string  `json:"goal,omitempty" jsonschema:"e.g. basic conversation (up to 120 chars)"`
	GoalDeadline              *string  `json:"goal_deadline,omitempty" jsonschema:"YYYY-MM-DD, or empty to clear"`
	Romaji                    *bool    `json:"romaji,omitempty" jsonschema:"whether to show romaji"`
	Timezone                  *string  `json:"timezone,omitempty" jsonschema:"IANA zone, e.g. Asia/Kolkata"`
	TeachingNotesAppend       *string  `json:"teaching_notes_append,omitempty" jsonschema:"one short note on how to teach this learner (up to 400 chars); saved with today's date"`
	TeachingNotesReplace      *string  `json:"teaching_notes_replace,omitempty" jsonschema:"use rarely: rewrite all notes concisely, up to 2000 chars"`
	InterestsAdd              []string `json:"interests_add,omitempty" jsonschema:"up to 20, each up to 60 chars"`
	InterestsRemove           []string `json:"interests_remove,omitempty"`
	TranscriptionQuirksAdd    []string `json:"transcription_quirks_add,omitempty" jsonschema:"recurring speech-recognition errors, each up to 120 chars"`
	TranscriptionQuirksRemove []string `json:"transcription_quirks_remove,omitempty" jsonschema:"quirks that no longer happen"`
	ReviewCapText             *int     `json:"review_cap_text,omitempty" jsonschema:"due words per text lesson, 0 to 40"`
	ReviewCapVoice            *int     `json:"review_cap_voice,omitempty" jsonschema:"due words per voice lesson, 0 to 30"`
}

func (p ProfileIn) patch() app.ProfilePatch {
	return app.ProfilePatch{Name: p.Name, Level: p.Level, Goal: p.Goal, GoalDeadline: p.GoalDeadline, Timezone: p.Timezone,
		TeachingNotesAppend: p.TeachingNotesAppend, TeachingNotesReplace: p.TeachingNotesReplace, Romaji: p.Romaji,
		InterestsAdd: p.InterestsAdd, InterestsRemove: p.InterestsRemove, QuirksAdd: p.TranscriptionQuirksAdd, QuirksRemove: p.TranscriptionQuirksRemove,
		ReviewCapText: p.ReviewCapText, ReviewCapVoice: p.ReviewCapVoice}
}

// Validate implements input. The rules live in app, so every caller gets the same ones.
func (p ProfileIn) Validate() error { return nil }

// UpdateProfileOut is update_profile's output.
type UpdateProfileOut struct {
	OnboardingNeeded bool       `json:"onboarding_needed"`
	Learner          LearnerOut `json:"learner"`
}

// StartIn is start_session's input.
type StartIn struct {
	Mode       string `json:"mode,omitempty" jsonschema:"text (default) or voice"`
	MaxReviews *int   `json:"max_reviews,omitempty" jsonschema:"override the number of due words returned, 0 to 30; defaults to the profile cap for the mode"`
}

// AddWordsIn is add_words' input.
type AddWordsIn struct {
	SessionRef
	Words []WordIn `json:"words" jsonschema:"1 to 30 words"`
}

// RecordIn is record_reviews' input.
type RecordIn struct {
	SessionRef
	Reviews []ReviewIn `json:"reviews" jsonschema:"1 to 30 reviews"`
}

// SearchIn is search_words' input.
type SearchIn struct {
	Query string `json:"query" jsonschema:"Japanese (kanji or kana), romaji, or English (1 to 60 chars)"`
	Limit int    `json:"limit,omitempty" jsonschema:"max results, 1 to 20, default 8"`
}

// EndIn is end_session's input.
type EndIn struct {
	SessionRef
	Summary                   string      `json:"summary" jsonschema:"2 to 4 sentences: what you did and how it went (up to 600 chars)"`
	Minutes                   *int        `json:"minutes,omitempty" jsonschema:"1 to 240; omit to use wall-clock time"`
	Mode                      string      `json:"mode,omitempty" jsonschema:"text, voice or mixed"`
	NewWords                  []WordIn    `json:"new_words,omitempty" jsonschema:"words taught in this lesson, up to 30"`
	Reviews                   []ReviewIn  `json:"reviews,omitempty" jsonschema:"graded reviews, up to 30"`
	Mistakes                  []MistakeIn `json:"mistakes,omitempty" jsonschema:"recurring error patterns and correct uses, up to 20"`
	ProfileUpdates            *ProfileIn  `json:"profile_updates,omitempty" jsonschema:"anything learned about the learner, as in update_profile"`
	NextPlan                  string      `json:"next_plan,omitempty" jsonschema:"what to do next lesson (up to 300 chars)"`
	GoodSentences             []string    `json:"good_sentences,omitempty" jsonschema:"up to 5 sentences the learner said well, verbatim"`
	LongestJapaneseStretchMin *float64    `json:"longest_japanese_stretch_min,omitempty" jsonschema:"longest stretch the learner stayed in Japanese, minutes, your estimate"`
	EnglishSwitches           *int        `json:"english_switches,omitempty" jsonschema:"how many times the learner switched to English"`
	UnitCompleted             bool        `json:"unit_completed,omitempty" jsonschema:"true only after the learner passed the current unit's checkpoint conversation"`
}

// UnitIn is one week of a course plan (ARCHITECTURE 8.10).
type UnitIn struct {
	Week          int      `json:"week" jsonschema:"1, 2, 3 and so on"`
	Situation     string   `json:"situation" jsonschema:"a real situation, e.g. introduce yourself"`
	GrammarPoints []string `json:"grammar_points" jsonschema:"1 to 2 grammar points, up to 4"`
	TargetWords   int      `json:"target_words,omitempty" jsonschema:"5 to 50, default 20"`
	CanDo         string   `json:"can_do" jsonschema:"one can-do statement"`
	Checkpoint    string   `json:"checkpoint" jsonschema:"the end-of-week checkpoint conversation"`
}

// SetCoursePlanIn is set_course_plan's input.
type SetCoursePlanIn struct {
	Title           string   `json:"title" jsonschema:"e.g. Basic conversation in 3 months (up to 120 chars)"`
	Goal            string   `json:"goal" jsonschema:"what the plan leads to (up to 200 chars)"`
	StartDate       string   `json:"start_date,omitempty" jsonschema:"YYYY-MM-DD, default today (local)"`
	ReplaceExisting bool     `json:"replace_existing,omitempty" jsonschema:"true only after the learner agreed to replace their current plan"`
	Units           []UnitIn `json:"units" jsonschema:"1 to 52 units, one per week"`
}

// Validate implements input. The rules live in app.
func (SetCoursePlanIn) Validate() error { return nil }

// GetProgressIn is get_progress's input.
type GetProgressIn struct {
	Days int `json:"days,omitempty" jsonschema:"7 to 365, default 30"`
}

// Validate implements input.
func (in GetProgressIn) Validate() error {
	if in.Days != 0 && (in.Days < 7 || in.Days > 365) {
		return bad("days", "must be 7 to 365")
	}
	return nil
}

func bad(field, msg string) error { return &domain.KiokuError{Field: field, Message: msg} }

// runes checks that s has between lo and hi characters.
func runes(field, s string, lo, hi int) error {
	if strings.ContainsRune(s, 0) {
		return bad(field, "contains a NUL character")
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(s)); n < lo || n > hi {
		if lo == 0 {
			return bad(field, fmt.Sprintf("must be at most %d characters", hi))
		}
		return bad(field, fmt.Sprintf("must be %d to %d characters", lo, hi))
	}
	return nil
}

func count(field string, n, lo, hi int) error {
	if n < lo || n > hi {
		return bad(field, fmt.Sprintf("must have %d to %d items", lo, hi))
	}
	return nil
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

var (
	patternKey = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)
	categories = []string{"particle", "conjugation", "word_choice", "register", "word_order", "pronunciation", "other"}
)

func (m MistakeIn) check(at string) error {
	if !patternKey.MatchString(m.PatternKey) {
		return bad(at+".pattern_key", "must be kebab-case, such as particle-ni-vs-de")
	}
	if !slices.Contains(categories, m.Category) {
		return bad(at+".category", "must be particle, conjugation, word_choice, register, word_order, pronunciation or other")
	}
	if !slices.Contains([]string{"", "error", "correct_use"}, m.Kind) {
		return bad(at+".kind", "must be error or correct_use")
	}
	return firstErr(runes(at+".pattern_key", m.PatternKey, 1, 60), runes(at+".description", m.Description, 0, 200),
		runes(at+".wrong", m.Wrong, 0, 200), runes(at+".right", m.Right, 0, 200))
}

func checkMistakes(field string, items []MistakeIn, lo int) error {
	if err := count(field, len(items), lo, 20); err != nil {
		return err
	}
	for i, m := range items {
		if err := m.check(fmt.Sprintf("%s[%d]", field, i)); err != nil {
			return err
		}
	}
	return nil
}

// Validate implements input.
func (in LogMistakesIn) Validate() error { return checkMistakes("items", in.Items, 1) }

var partsOfSpeech = []string{"", "noun", "verb", "i_adj", "na_adj", "adverb", "expression", "particle", "counter", "other"}

func (w WordIn) check(at string) error {
	if !slices.Contains(partsOfSpeech, w.PartOfSpeech) {
		return bad(at+".part_of_speech", "must be noun, verb, i_adj, na_adj, adverb, expression, particle, counter or other")
	}
	if err := count(at+".tags", len(w.Tags), 0, 5); err != nil {
		return err
	}
	for i, tag := range w.Tags {
		if err := runes(fmt.Sprintf("%s.tags[%d]", at, i), tag, 1, 30); err != nil {
			return err
		}
	}
	return firstErr(runes(at+".word", w.Word, 1, 40), runes(at+".reading", w.Reading, 1, 60),
		runes(at+".meaning", w.Meaning, 1, 120), runes(at+".example_ja", w.ExampleJA, 0, 200),
		runes(at+".example_en", w.ExampleEN, 0, 200))
}

func (r ReviewIn) check(at string) error {
	if !slices.Contains([]string{"recalled", "recalled_with_hint", "failed"}, r.Result) {
		return bad(at+".result", "must be recalled, recalled_with_hint or failed")
	}
	if !slices.Contains([]string{"", "production", "woven", "recognition_voice"}, r.Mode) {
		return bad(at+".mode", "must be production, woven or recognition_voice")
	}
	return firstErr(runes(at+".word", r.Word, 1, 40), runes(at+".note", r.Note, 0, 200), runes(at+".answer", r.Answer, 0, 200))
}

func checkWords(field string, words []WordIn, lo int) error {
	if err := count(field, len(words), lo, 30); err != nil {
		return err
	}
	for i, w := range words {
		if err := w.check(fmt.Sprintf("%s[%d]", field, i)); err != nil {
			return err
		}
	}
	return nil
}

func checkReviews(field string, reviews []ReviewIn, lo int) error {
	if err := count(field, len(reviews), lo, 30); err != nil {
		return err
	}
	for i, r := range reviews {
		if err := r.check(fmt.Sprintf("%s[%d]", field, i)); err != nil {
			return err
		}
	}
	return nil
}

func checkMode(field, mode string, allowed ...string) error {
	if mode != "" && !slices.Contains(allowed, mode) {
		n := len(allowed)
		return bad(field, "must be "+strings.Join(allowed[:n-1], ", ")+" or "+allowed[n-1])
	}
	return nil
}

// Validate implements input.
func (in StartIn) Validate() error {
	if in.MaxReviews != nil && (*in.MaxReviews < 0 || *in.MaxReviews > app.MaxReviews) {
		return bad("max_reviews", fmt.Sprintf("must be 0 to %d", app.MaxReviews))
	}
	return checkMode("mode", in.Mode, "text", "voice")
}

// Validate implements input.
func (in AddWordsIn) Validate() error { return checkWords("words", in.Words, 1) }

// Validate implements input.
func (in RecordIn) Validate() error { return checkReviews("reviews", in.Reviews, 1) }

// Validate implements input.
func (in SearchIn) Validate() error {
	if in.Limit < 0 || in.Limit > 20 {
		return bad("limit", "must be 1 to 20")
	}
	return runes("query", in.Query, 1, 60)
}

// Validate implements input.
func (in EndIn) Validate() error {
	if in.Minutes != nil && (*in.Minutes < 1 || *in.Minutes > app.MaxMinutes) {
		return bad("minutes", fmt.Sprintf("must be 1 to %d", app.MaxMinutes))
	}
	if s := in.LongestJapaneseStretchMin; s != nil && (*s < 0 || *s > 240) {
		return bad("longest_japanese_stretch_min", "must be 0 to 240")
	}
	if s := in.EnglishSwitches; s != nil && (*s < 0 || *s > 1000) {
		return bad("english_switches", "must be 0 to 1000")
	}
	if err := count("good_sentences", len(in.GoodSentences), 0, 5); err != nil {
		return err
	}
	for i, s := range in.GoodSentences {
		if err := runes(fmt.Sprintf("good_sentences[%d]", i), s, 1, 200); err != nil {
			return err
		}
	}
	return firstErr(runes("summary", in.Summary, 1, 600), runes("next_plan", in.NextPlan, 0, 300),
		checkMode("mode", in.Mode, "text", "voice", "mixed"),
		checkWords("new_words", in.NewWords, 0), checkReviews("reviews", in.Reviews, 0), checkMistakes("mistakes", in.Mistakes, 0))
}

// ---- outputs (ARCHITECTURE 8.3 to 8.7); dates are learner-local YYYY-MM-DD ----

// TodayOut is the learner's local day and time.
type TodayOut struct {
	LocalDate string `json:"local_date"`
	Weekday   string `json:"weekday"`
	LocalTime string `json:"local_time"`
	Timezone  string `json:"timezone"`
}

// LearnerOut describes the learner.
type LearnerOut struct {
	Name                string   `json:"name"`
	Level               string   `json:"level,omitempty"`
	Goal                string   `json:"goal,omitempty"`
	GoalDeadline        string   `json:"goal_deadline,omitempty"`
	DaysLeft            *int     `json:"days_left,omitempty"`
	Romaji              bool     `json:"romaji"`
	NativeLanguage      string   `json:"native_language"`
	Interests           []string `json:"interests"`
	TeachingNotes       string   `json:"teaching_notes"`
	TranscriptionQuirks []string `json:"transcription_quirks"`
}

// StreakOut is the practice streak.
type StreakOut struct {
	Current        int  `json:"current"`
	Longest        int  `json:"longest"`
	PracticedToday bool `json:"practiced_today"`
}

// LastSessionOut is the previous lesson.
type LastSessionOut struct {
	Date                string          `json:"date"`
	DaysAgo             int             `json:"days_ago"`
	Summary             string          `json:"summary"`
	NextPlan            string          `json:"next_plan"`
	GoodSentences       []string        `json:"good_sentences"`
	LongestJPStretchMin *float64        `json:"longest_jp_stretch_min,omitempty"`
	EnglishSwitches     *int            `json:"english_switches,omitempty"`
	SavedAt             string          `json:"saved_at,omitempty" jsonschema:"when that lesson was saved, local time with offset (RFC 3339)"`
	Saved               *LessonSavedOut `json:"saved,omitempty" jsonschema:"what that lesson saved"`
}

// LessonSavedOut counts what a finished lesson saved.
type LessonSavedOut struct {
	WordsAdded int `json:"words_added"`
	Reviews    int `json:"reviews"`
	Mistakes   int `json:"mistakes"`
}

// ReviewItemOut is a due word.
type ReviewItemOut struct {
	Word          string `json:"word"`
	Reading       string `json:"reading"`
	Meaning       string `json:"meaning"`
	ExampleJA     string `json:"example_ja,omitempty"`
	Lapses        int    `json:"lapses"`
	LastResult    string `json:"last_result,omitempty"`
	SuggestedMode string `json:"suggested_mode"`
}

// ReviewsOut are the due words.
type ReviewsOut struct {
	DueTotal int             `json:"due_total"`
	Items    []ReviewItemOut `json:"items"`
}

// StatsOut are the learner's totals.
type StatsOut struct {
	WordsTotal    int `json:"words_total"`
	WordsMature   int `json:"words_mature"`
	SessionsTotal int `json:"sessions_total"`
	MinutesLast7d int `json:"minutes_last_7d"`
}

// CourseOut is the current course unit.
type CourseOut struct {
	Week          int      `json:"week"`
	TotalWeeks    int      `json:"total_weeks"`
	Situation     string   `json:"situation"`
	GrammarPoints []string `json:"grammar_points"`
	CanDo         string   `json:"can_do"`
	Checkpoint    string   `json:"checkpoint"`
	WordsAdded    int      `json:"words_added"`
	WordsTarget   int      `json:"words_target"`
	Pace          string   `json:"pace"`
	WeeksBehind   int      `json:"weeks_behind"`
}

func courseOut(c *app.CourseUnit) *CourseOut {
	if c == nil {
		return nil
	}
	return &CourseOut{Week: c.Week, TotalWeeks: c.TotalWeeks, Situation: c.Situation, GrammarPoints: orEmpty(c.GrammarPoints),
		CanDo: c.CanDo, Checkpoint: c.Checkpoint, WordsAdded: c.WordsAdded, WordsTarget: c.WordsTarget, Pace: c.Pace, WeeksBehind: c.WeeksBehind}
}

// NextUnitOut is the unit that became current.
type NextUnitOut struct {
	Week      int    `json:"week"`
	Situation string `json:"situation"`
}

// CourseEndOut is end_session's course result.
type CourseEndOut struct {
	UnitCompleted bool         `json:"unit_completed"`
	NextUnit      *NextUnitOut `json:"next_unit"`
}

// PlanOut is set_course_plan's output.
type PlanOut struct {
	Title       string `json:"title"`
	TotalWeeks  int    `json:"total_weeks"`
	CurrentWeek int    `json:"current_week"`
	StartDate   string `json:"start_date"`
	EndDate     string `json:"end_date"`
}

// ProgressOut is get_progress's output (ARCHITECTURE 8.11).
type ProgressOut struct {
	Range struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"range"`
	Practice struct {
		DaysPractised int       `json:"days_practised"`
		Sessions      int       `json:"sessions"`
		Minutes       int       `json:"minutes"`
		Streak        StreakOut `json:"streak"`
	} `json:"practice"`
	Vocabulary struct {
		Total        int `json:"total"`
		AddedInRange int `json:"added_in_range"`
		Mature       int `json:"mature"`
		Learning     int `json:"learning"`
		DueToday     int `json:"due_today"`
	} `json:"vocabulary"`
	Reviews struct {
		Count    int     `json:"count"`
		PassRate float64 `json:"pass_rate"`
		HintRate float64 `json:"hint_rate"`
	} `json:"reviews"`
	Speaking struct {
		Weeks []SpeakingWeekOut `json:"weeks"`
	} `json:"speaking"`
	Mistakes struct {
		Active       int             `json:"active"`
		FixedInRange int             `json:"fixed_in_range"`
		Top          []TopMistakeOut `json:"top"`
	} `json:"mistakes"`
	Course *CourseOut `json:"course"`
}

// SpeakingWeekOut averages one 7-day block; null means nothing was reported.
type SpeakingWeekOut struct {
	WeekStart          string   `json:"week_start"`
	AvgJPStretchMin    *float64 `json:"avg_jp_stretch_min"`
	AvgEnglishSwitches *float64 `json:"avg_english_switches"`
}

// TopMistakeOut is an open pattern.
type TopMistakeOut struct {
	PatternKey string `json:"pattern_key"`
	Errors     int    `json:"errors"`
}

func progressOut(p app.Progress) ProgressOut {
	var o ProgressOut
	o.Range.From, o.Range.To = p.From.String(), p.To.String()
	o.Practice.DaysPractised, o.Practice.Sessions, o.Practice.Minutes = p.DaysPractised, p.Sessions, p.Minutes
	o.Practice.Streak = StreakOut{Current: p.Streak.Current, Longest: p.Streak.Longest, PracticedToday: p.Streak.PracticedToday}
	o.Vocabulary.Total, o.Vocabulary.AddedInRange, o.Vocabulary.Mature = p.Words.Total, p.Words.AddedSince, p.Words.Mature
	o.Vocabulary.Learning, o.Vocabulary.DueToday = p.Words.Learning, p.DueToday
	o.Reviews.Count, o.Reviews.PassRate, o.Reviews.HintRate = p.Reviews, round2(p.PassRate), round2(p.HintRate)
	o.Speaking.Weeks = []SpeakingWeekOut{}
	for _, w := range p.Speaking {
		o.Speaking.Weeks = append(o.Speaking.Weeks, SpeakingWeekOut{WeekStart: w.WeekStart.String(),
			AvgJPStretchMin: round2p(w.AvgJPStretchMin), AvgEnglishSwitches: round2p(w.AvgEnglishSwitches)})
	}
	o.Mistakes.Active, o.Mistakes.FixedInRange, o.Mistakes.Top = p.MistakesActive, p.MistakesFixed, []TopMistakeOut{}
	for _, m := range p.TopMistakes {
		o.Mistakes.Top = append(o.Mistakes.Top, TopMistakeOut{PatternKey: m.Key, Errors: m.Errors})
	}
	o.Course = courseOut(p.Course)
	return o
}

func round2(f float64) float64 { return math.Round(f*100) / 100 }

func round2p(f *float64) *float64 {
	if f == nil {
		return nil
	}
	v := round2(*f)
	return &v
}

// FocusMistakeOut is a pattern to work on.
type FocusMistakeOut struct {
	PatternKey   string `json:"pattern_key"`
	Category     string `json:"category"`
	Description  string `json:"description"`
	ExampleWrong string `json:"example_wrong,omitempty"`
	ExampleRight string `json:"example_right,omitempty"`
	Errors       int    `json:"errors"`
	Status       string `json:"status"`
}

// StartOut is start_session's output. The course arrives in M3.
type StartOut struct {
	SessionID        string            `json:"session_id"`
	Resumed          bool              `json:"resumed"`
	OnboardingNeeded bool              `json:"onboarding_needed"`
	Today            TodayOut          `json:"today"`
	Learner          LearnerOut        `json:"learner"`
	Streak           StreakOut         `json:"streak"`
	LastSession      *LastSessionOut   `json:"last_session"`
	Reviews          ReviewsOut        `json:"reviews"`
	FocusMistakes    []FocusMistakeOut `json:"focus_mistakes"`
	KnownPatternKeys []string          `json:"known_pattern_keys"`
	Stats            StatsOut          `json:"stats"`
	Course           *CourseOut        `json:"course"`
	GradingWarning   string            `json:"grading_warning,omitempty" jsonschema:"present only when nearly all recent reviews were graded recalled; grade more strictly"`
	EvidenceWarning  string            `json:"evidence_warning,omitempty" jsonschema:"present only when few recent reviews included the learner answer; send answer with every review"`
}

// AddedOut is a new word.
type AddedOut struct {
	Word        string `json:"word"`
	FirstReview string `json:"first_review"`
}

// KnownOut is a word already saved.
type KnownOut struct {
	Word       string `json:"word"`
	FirstSeen  string `json:"first_seen"`
	Encounters int    `json:"encounters"`
}

// AddWordsOut is add_words' output.
type AddWordsOut struct {
	SessionID    string     `json:"session_id"`
	Added        []AddedOut `json:"added"`
	AlreadyKnown []KnownOut `json:"already_known"`
}

// RecordedOut is a review that changed the schedule.
type RecordedOut struct {
	Word         string `json:"word"`
	Result       string `json:"result"`
	NextReview   string `json:"next_review"`
	IntervalDays int    `json:"interval_days"`
}

// RecordOut is record_reviews' output.
type RecordOut struct {
	SessionID  string        `json:"session_id"`
	Recorded   []RecordedOut `json:"recorded"`
	Duplicates []string      `json:"duplicates"`
	Unknown    []string      `json:"unknown"`
}

// FoundOut is a search result.
type FoundOut struct {
	Word       string `json:"word"`
	Reading    string `json:"reading"`
	Meaning    string `json:"meaning"`
	FirstSeen  string `json:"first_seen"`
	State      string `json:"state"`
	NextReview string `json:"next_review"`
	Lapses     int    `json:"lapses"`
}

// SearchOut is search_words' output.
type SearchOut struct {
	TotalWords int        `json:"total_words"`
	Results    []FoundOut `json:"results"`
}

// PatternOut is a mistake pattern after an observation.
type PatternOut struct {
	PatternKey    string `json:"pattern_key"`
	Status        string `json:"status,omitempty"`
	Errors        int    `json:"errors"`
	CorrectStreak int    `json:"correct_streak"`
	Changed       string `json:"changed"`
	Problem       string `json:"problem,omitempty"`
}

// LogMistakesOut is log_mistakes' output.
type LogMistakesOut struct {
	SessionID string       `json:"session_id"`
	Patterns  []PatternOut `json:"patterns"`
}

// SavedOut counts what end_session stored.
type SavedOut struct {
	WordsAdded int `json:"words_added"`
	WordsKnown int `json:"words_known"`
	Reviews    int `json:"reviews"`
	Duplicates int `json:"duplicates"`
	Mistakes   int `json:"mistakes"`
}

// EndSessionOut describes the closed lesson.
type EndSessionOut struct {
	Minutes   int    `json:"minutes"`
	LocalDate string `json:"local_date"`
}

// EndOut is end_session's output.
type EndOut struct {
	SessionID   string        `json:"session_id"`
	Saved       SavedOut      `json:"saved"`
	Unknown     []string      `json:"unknown"`
	Mistakes    []PatternOut  `json:"mistakes"`
	Session     EndSessionOut `json:"session"`
	Streak      StreakOut     `json:"streak"`
	DueTomorrow int           `json:"due_tomorrow"`
	Course      *CourseEndOut `json:"course"`
}

// ---- registration ----

func user(ctx context.Context) (uuid.UUID, error) {
	id, ok := auth.UserID(ctx)
	if !ok {
		return uuid.UUID{}, bad("", "not signed in")
	}
	return id, nil
}

func nonDestructive() *bool { f := false; return &f }

func toWords(in []WordIn) []app.WordInput {
	out := make([]app.WordInput, 0, len(in))
	for _, w := range in {
		out = append(out, app.WordInput{Word: trim(w.Word), Reading: trim(w.Reading), Meaning: trim(w.Meaning),
			ExampleJA: trim(w.ExampleJA), ExampleEN: trim(w.ExampleEN), PartOfSpeech: w.PartOfSpeech, Tags: trimAll(w.Tags)})
	}
	return out
}

func toReviews(in []ReviewIn) []app.ReviewInput {
	out := make([]app.ReviewInput, 0, len(in))
	for _, r := range in {
		out = append(out, app.ReviewInput{Word: trim(r.Word), Result: r.Result, Mode: r.Mode, Note: trim(r.Note), Answer: trim(r.Answer)})
	}
	return out
}

// trim removes surrounding spaces, so the stored text is the text the limits measured.
func trim(s string) string { return strings.TrimSpace(s) }

func trimAll(s []string) []string {
	out := make([]string, 0, len(s))
	for _, x := range s {
		out = append(out, trim(x))
	}
	return out
}

func toMistakes(in []MistakeIn) []app.MistakeInput {
	out := make([]app.MistakeInput, 0, len(in))
	for _, m := range in {
		out = append(out, app.MistakeInput{PatternKey: m.PatternKey, Category: m.Category, Kind: m.Kind,
			Description: trim(m.Description), Wrong: trim(m.Wrong), Right: trim(m.Right)})
	}
	return out
}

func patternsOut(rs []app.MistakeResult) []PatternOut {
	out := []PatternOut{}
	for _, r := range rs {
		out = append(out, PatternOut{PatternKey: r.PatternKey, Status: r.Status, Errors: r.Errors,
			CorrectStreak: r.Streak, Changed: r.Changed, Problem: r.Problem})
	}
	return out
}

func profilePatch(p *ProfileIn) *app.ProfilePatch {
	if p == nil {
		return nil
	}
	patch := p.patch()
	return &patch
}

func learnerOut(l app.Learner) LearnerOut {
	out := LearnerOut{Name: l.Name, Level: l.Level, Goal: l.Goal, Romaji: l.Romaji, NativeLanguage: l.NativeLanguage,
		Interests: orEmpty(l.Interests), TeachingNotes: l.TeachingNotes, TranscriptionQuirks: orEmpty(l.Quirks)}
	if l.GoalDeadline != (domain.Date{}) {
		days := l.DaysLeft
		out.GoalDeadline, out.DaysLeft = l.GoalDeadline.String(), &days
	}
	return out
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

func addLessonTools(reg *registry, l *app.Lessons) {
	addTool(reg, &mcp.Tool{
		Name:  "start_session",
		Title: "Start or resume a Japanese lesson",
		Description: "Call this FIRST at the start of any Japanese practice conversation, before your first teaching reply. " +
			"It opens (or resumes) today's lesson and returns everything you need: the learner profile and teaching notes, " +
			"streak, last lesson's plan and words due for review. Pass mode \"voice\" when in voice mode.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: nonDestructive(), OpenWorldHint: nonDestructive()},
	}, func(ctx context.Context, in StartIn) (string, StartOut, error) {
		id, err := user(ctx)
		if err != nil {
			return "", StartOut{}, err
		}
		b, err := l.Start(ctx, id, in.Mode, in.MaxReviews)
		if err != nil {
			return "", StartOut{}, err
		}
		setSession(ctx, b.SessionID)
		return StartText(b), startOut(b), nil
	})
	addTool(reg, &mcp.Tool{
		Name:  "add_words",
		Title: "Save words taught",
		Description: "Save words you just taught so they get scheduled for review. Safe to call again with the same words: " +
			"a word already saved keeps its meaning, reading and schedule, and only gains a missing example. " +
			"Call after introducing new words, or include them in end_session instead.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: nonDestructive(), OpenWorldHint: nonDestructive()},
	}, func(ctx context.Context, in AddWordsIn) (string, AddWordsOut, error) {
		id, err := user(ctx)
		if err != nil {
			return "", AddWordsOut{}, err
		}
		a, err := l.Words.Add(ctx, id, in.SessionID, toWords(in.Words))
		if err != nil {
			return "", AddWordsOut{}, err
		}
		setSession(ctx, a.SessionID)
		out := AddWordsOut{SessionID: a.SessionID.String(), Added: []AddedOut{}, AlreadyKnown: []KnownOut{}}
		for _, w := range a.New {
			out.Added = append(out.Added, AddedOut{Word: w.Word, FirstReview: w.FirstReview.String()})
		}
		for _, w := range a.Known {
			out.AlreadyKnown = append(out.AlreadyKnown, KnownOut{Word: w.Word, FirstSeen: w.FirstSeen.String(), Encounters: w.Encounters})
		}
		return addText(out), out, nil
	})
	addTool(reg, &mcp.Tool{
		Name:  "record_reviews",
		Title: "Record review results",
		Description: "Report how the learner did on review words. Grade honestly: recalled = produced it with no help; " +
			"recalled_with_hint = needed a hint; failed = couldn't produce it. Only grade a woven word if the learner USED it " +
			"correctly without being prompted; if they merely understood you, don't report it. Each word counts once per " +
			"lesson; duplicates are ignored.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: nonDestructive(), OpenWorldHint: nonDestructive()},
	}, func(ctx context.Context, in RecordIn) (string, RecordOut, error) {
		id, err := user(ctx)
		if err != nil {
			return "", RecordOut{}, err
		}
		r, err := l.Reviews.Record(ctx, id, in.SessionID, toReviews(in.Reviews))
		if err != nil {
			return "", RecordOut{}, err
		}
		setSession(ctx, r.SessionID)
		out := recordOut(r)
		return recordText(out), out, nil
	})
	addTool(reg, &mcp.Tool{
		Name:  "log_mistakes",
		Title: "Record recurring mistakes",
		Description: "Record recurring error PATTERNS (not one-off slips), and correct uses of patterns you're tracking. " +
			"Do NOT log speech-recognition errors, words the learner simply hasn't learned yet (use add_words), or single typos. " +
			"Reuse existing pattern keys from start_session known_pattern_keys. Three correct uses in a row mark a pattern fixed.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: nonDestructive(), OpenWorldHint: nonDestructive()},
	}, func(ctx context.Context, in LogMistakesIn) (string, LogMistakesOut, error) {
		id, err := user(ctx)
		if err != nil {
			return "", LogMistakesOut{}, err
		}
		got, err := l.LogMistakes(ctx, id, in.SessionID, toMistakes(in.Items))
		if err != nil {
			return "", LogMistakesOut{}, err
		}
		setSession(ctx, got.SessionID)
		out := LogMistakesOut{SessionID: got.SessionID.String(), Patterns: patternsOut(got.Results)}
		return mistakesText(out.Patterns), out, nil
	})
	addTool(reg, &mcp.Tool{
		Name:  "update_profile",
		Title: "Save what you learned about the learner",
		Description: "Save facts about the learner and how to teach them: onboarding answers, teaching notes (how to pitch " +
			"questions, pacing), interests, speech-recognition quirks, goal and deadline, romaji preference, time zone. " +
			"Omitted fields stay as they are.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: nonDestructive(), OpenWorldHint: nonDestructive()},
	}, func(ctx context.Context, in ProfileIn) (string, UpdateProfileOut, error) {
		id, err := user(ctx)
		if err != nil {
			return "", UpdateProfileOut{}, err
		}
		got, err := l.UpdateProfile(ctx, id, in.patch())
		if err != nil {
			return "", UpdateProfileOut{}, err
		}
		out := UpdateProfileOut{OnboardingNeeded: got.OnboardingNeeded, Learner: learnerOut(got.Learner)}
		text := "Profile saved."
		if got.OnboardingNeeded {
			text += " Still needed for onboarding: level and goal."
		}
		return text, out, nil
	})
	addTool(reg, &mcp.Tool{
		Name:        "search_words",
		Title:       "Search learned words",
		Description: "Check whether the learner already knows a word. Accepts Japanese (kanji or kana), romaji, or English.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: nonDestructive(), OpenWorldHint: nonDestructive()},
	}, func(ctx context.Context, in SearchIn) (string, SearchOut, error) {
		id, err := user(ctx)
		if err != nil {
			return "", SearchOut{}, err
		}
		r, err := l.Words.Search(ctx, id, in.Query, in.Limit)
		if err != nil {
			return "", SearchOut{}, err
		}
		out := SearchOut{TotalWords: r.TotalWords, Results: []FoundOut{}}
		for _, f := range r.Results {
			out.Results = append(out.Results, FoundOut{Word: f.Word, Reading: f.Reading, Meaning: f.Meaning,
				FirstSeen: f.FirstSeen.String(), State: f.State, NextReview: f.NextReview.String(), Lapses: f.Lapses})
		}
		return searchText(out), out, nil
	})
	addTool(reg, &mcp.Tool{
		Name:  "end_session",
		Title: "Save and finish the lesson",
		Description: "Call this at the END of every lesson, even a short one, and in voice mode. It saves everything in one " +
			"call: summary, new words, review results, next-lesson plan and speaking metrics. Include items even if you " +
			"already saved some mid-lesson; duplicates are handled safely.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: nonDestructive(), OpenWorldHint: nonDestructive()},
	}, func(ctx context.Context, in EndIn) (string, EndOut, error) {
		id, err := user(ctx)
		if err != nil {
			return "", EndOut{}, err
		}
		e, err := l.End(ctx, id, app.EndInput{SessionID: in.SessionID, Summary: trim(in.Summary), Minutes: in.Minutes, Mode: in.Mode,
			NewWords: toWords(in.NewWords), Reviews: toReviews(in.Reviews), Mistakes: toMistakes(in.Mistakes), Profile: profilePatch(in.ProfileUpdates), NextPlan: trim(in.NextPlan), GoodSentences: trimAll(in.GoodSentences),
			LongestJPStretchMin: in.LongestJapaneseStretchMin, EnglishSwitches: in.EnglishSwitches, UnitCompleted: in.UnitCompleted})
		if err != nil {
			return "", EndOut{}, err
		}
		setSession(ctx, e.SessionID)
		out := EndOut{SessionID: e.SessionID.String(), Unknown: orEmpty(e.Unknown), Mistakes: patternsOut(e.Mistakes),
			Saved: SavedOut{WordsAdded: e.Saved.WordsAdded, WordsKnown: e.Saved.WordsKnown, Reviews: e.Saved.Reviews,
				Duplicates: e.Saved.Duplicates, Mistakes: e.Saved.Mistakes},
			Session: EndSessionOut{Minutes: e.Minutes, LocalDate: e.LocalDate.String()},
			Streak:  StreakOut{Current: e.Streak.Current, Longest: e.Streak.Longest, PracticedToday: e.Streak.PracticedToday}, DueTomorrow: e.DueTomorrow}
		if c := e.Course; c != nil {
			out.Course = &CourseEndOut{UnitCompleted: c.UnitCompleted}
			if c.NextUnit != nil {
				out.Course.NextUnit = &NextUnitOut{Week: c.NextUnit.Week, Situation: c.NextUnit.Situation}
			}
		}
		return endText(out), out, nil
	})
	addTool(reg, &mcp.Tool{
		Name:  "set_course_plan",
		Title: "Save a course plan",
		Description: "Save a multi-week course plan you designed with the learner. Each week is one unit: a real situation, " +
			"1 to 2 grammar points, about 20 target words, one can-do statement, and an end-of-week checkpoint conversation. " +
			"Replaces the current active plan only if replace_existing is true.",
		Annotations: &mcp.ToolAnnotations{DestructiveHint: nonDestructive(), OpenWorldHint: nonDestructive()},
	}, func(ctx context.Context, in SetCoursePlanIn) (string, PlanOut, error) {
		id, err := user(ctx)
		if err != nil {
			return "", PlanOut{}, err
		}
		units := make([]app.UnitInput, len(in.Units))
		for i, u := range in.Units {
			units[i] = app.UnitInput{Week: u.Week, Situation: u.Situation, GrammarPoints: u.GrammarPoints, TargetWords: u.TargetWords,
				CanDo: u.CanDo, Checkpoint: u.Checkpoint}
		}
		got, err := l.SetCoursePlan(ctx, id, app.PlanInput{Title: in.Title, Goal: in.Goal, StartDate: in.StartDate,
			ReplaceExisting: in.ReplaceExisting, Units: units})
		if err != nil {
			return "", PlanOut{}, err
		}
		out := PlanOut{Title: got.Title, TotalWeeks: got.TotalWeeks, CurrentWeek: got.CurrentWeek, StartDate: got.StartDate.String(),
			EndDate: got.EndDate.String()}
		return fmt.Sprintf("Plan saved: %q, %d weeks from %s to %s. Week 1 is current.", out.Title, out.TotalWeeks, out.StartDate, out.EndDate), out, nil
	})
	addTool(reg, &mcp.Tool{
		Name:  "get_progress",
		Title: "Show the learner's progress",
		Description: "Get the learner's progress over the last days (default 30): practice days, minutes, streak, vocabulary, " +
			"review pass rate, speaking metrics by week, mistakes and the course unit. Call it when the learner asks how " +
			"they are doing, and use its real numbers.",
		Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true, DestructiveHint: nonDestructive(), OpenWorldHint: nonDestructive()},
	}, func(ctx context.Context, in GetProgressIn) (string, ProgressOut, error) {
		id, err := user(ctx)
		if err != nil {
			return "", ProgressOut{}, err
		}
		p, err := l.Progress(ctx, id, in.Days)
		if err != nil {
			return "", ProgressOut{}, err
		}
		out := progressOut(p)
		return progressText(out), out, nil
	})
}

func startOut(b app.Bundle) StartOut {
	l := b.Learner
	out := StartOut{
		SessionID: b.SessionID.String(), Resumed: b.Resumed, OnboardingNeeded: b.OnboardingNeeded,
		Today:         TodayOut{LocalDate: b.Today.Date.String(), Weekday: b.Today.Weekday, LocalTime: b.Today.Time, Timezone: b.Today.Zone},
		Learner:       learnerOut(l),
		Streak:        StreakOut{Current: b.Streak.Current, Longest: b.Streak.Longest, PracticedToday: b.Streak.PracticedToday},
		Reviews:       ReviewsOut{DueTotal: b.Reviews.DueTotal, Items: []ReviewItemOut{}},
		FocusMistakes: []FocusMistakeOut{}, KnownPatternKeys: orEmpty(b.KnownPatternKeys),
		Stats:  StatsOut{WordsTotal: b.Stats.WordsTotal, WordsMature: b.Stats.WordsMature, SessionsTotal: b.Stats.SessionsTotal, MinutesLast7d: b.Stats.MinutesLast7d},
		Course: courseOut(b.Course), GradingWarning: b.GradingWarning, EvidenceWarning: b.EvidenceWarning,
	}
	if s := b.LastSession; s != nil {
		ls := &LastSessionOut{Date: s.Date.String(), DaysAgo: s.DaysAgo, Summary: s.Summary, NextPlan: s.NextPlan, GoodSentences: orEmpty(s.GoodSentences)}
		if s.LongestJPStretchMin > 0 {
			v := s.LongestJPStretchMin
			ls.LongestJPStretchMin = &v
		}
		if s.EnglishSwitches >= 0 {
			v := s.EnglishSwitches
			ls.EnglishSwitches = &v
		}
		if sv := b.LastSaved; sv != nil {
			ls.SavedAt = sv.At.Format(time.RFC3339)
			ls.Saved = &LessonSavedOut{WordsAdded: sv.Words, Reviews: sv.Reviews, Mistakes: sv.Mistakes}
		}
		out.LastSession = ls
	}
	for _, f := range b.FocusMistakes {
		out.FocusMistakes = append(out.FocusMistakes, FocusMistakeOut{PatternKey: f.Key, Category: f.Category, Description: f.Description,
			ExampleWrong: f.ExampleWrong, ExampleRight: f.ExampleRight, Errors: f.Errors, Status: f.Status})
	}
	for _, it := range b.Reviews.Items {
		out.Reviews.Items = append(out.Reviews.Items, ReviewItemOut{Word: it.Word, Reading: it.Reading, Meaning: it.Meaning,
			ExampleJA: it.ExampleJA, Lapses: it.Lapses, LastResult: it.LastResult, SuggestedMode: it.SuggestedMode})
	}
	return out
}

func recordOut(r app.Recorded) RecordOut {
	out := RecordOut{SessionID: r.SessionID.String(), Recorded: []RecordedOut{}, Duplicates: orEmpty(r.Duplicates), Unknown: orEmpty(r.Unknown)}
	for _, d := range r.Done {
		out.Recorded = append(out.Recorded, RecordedOut{Word: d.Word, Result: d.Result, NextReview: d.NextReview.String(), IntervalDays: d.IntervalDays})
	}
	return out
}

// ---- compact texts ----

func addText(o AddWordsOut) string {
	var parts []string
	if len(o.Added) > 0 {
		var w []string
		for _, a := range o.Added {
			w = append(w, a.Word)
		}
		parts = append(parts, fmt.Sprintf("Saved %d new: %s (first review %s).", len(o.Added), strings.Join(w, ", "), o.Added[0].FirstReview))
	}
	if len(o.AlreadyKnown) > 0 {
		var w []string
		for _, k := range o.AlreadyKnown {
			w = append(w, fmt.Sprintf("%s (seen %d times since %s)", k.Word, k.Encounters, k.FirstSeen))
		}
		parts = append(parts, "Already known, schedule kept: "+strings.Join(w, ", ")+".")
	}
	return strings.Join(parts, " ")
}

func recordText(o RecordOut) string {
	var parts []string
	if len(o.Recorded) > 0 {
		var w []string
		for _, r := range o.Recorded {
			w = append(w, fmt.Sprintf("%s %s, next %s (%d days)", r.Word, r.Result, r.NextReview, r.IntervalDays))
		}
		parts = append(parts, fmt.Sprintf("Recorded %d: %s.", len(o.Recorded), strings.Join(w, "; ")))
	}
	if len(o.Duplicates) > 0 {
		parts = append(parts, "Already graded or taught in this lesson: "+strings.Join(o.Duplicates, ", ")+".")
	}
	if len(o.Unknown) > 0 {
		parts = append(parts, "Not in the word list (use add_words if you taught them): "+strings.Join(o.Unknown, ", ")+".")
	}
	if len(parts) == 0 {
		return "Nothing recorded."
	}
	return strings.Join(parts, " ")
}

func searchText(o SearchOut) string {
	if len(o.Results) == 0 {
		return fmt.Sprintf("No match among %d words.", o.TotalWords)
	}
	var w []string
	for _, f := range o.Results {
		w = append(w, fmt.Sprintf("%s(%s) %s, %s, next review %s", f.Word, f.Reading, cut(one(f.Meaning), 60), f.State, f.NextReview))
	}
	return fmt.Sprintf("%d of %d words match: %s", len(o.Results), o.TotalWords, strings.Join(w, " · "))
}

func mistakesText(ps []PatternOut) string {
	var w []string
	for _, p := range ps {
		if p.Problem != "" {
			w = append(w, fmt.Sprintf("%s not saved: %s", p.PatternKey, p.Problem))
			continue
		}
		w = append(w, fmt.Sprintf("%s %s (%d errors, %d correct in a row)", p.PatternKey, p.Changed, p.Errors, p.CorrectStreak))
	}
	return "Mistakes: " + strings.Join(w, "; ") + "."
}

func progressText(o ProgressOut) string {
	text := fmt.Sprintf("From %s to %s: practised %d days in %d lessons, %d minutes. Streak %d (longest %d). "+
		"Words: %d (%d new, %d mature, %d learning, %d due today). Reviews: %d, %.0f%% passed, %.0f%% with a hint. "+
		"Mistakes: %d open, %d fixed.", o.Range.From, o.Range.To, o.Practice.DaysPractised, o.Practice.Sessions, o.Practice.Minutes,
		o.Practice.Streak.Current, o.Practice.Streak.Longest, o.Vocabulary.Total, o.Vocabulary.AddedInRange, o.Vocabulary.Mature,
		o.Vocabulary.Learning, o.Vocabulary.DueToday, o.Reviews.Count, o.Reviews.PassRate*100, o.Reviews.HintRate*100,
		o.Mistakes.Active, o.Mistakes.FixedInRange)
	if c := o.Course; c != nil {
		text += " " + courseLine(c)
	}
	return text
}

// courseLine is the course unit in one sentence.
func courseLine(c *CourseOut) string {
	pace := strings.ReplaceAll(c.Pace, "_", " ")
	if c.Pace == "behind" {
		pace = fmt.Sprintf("%d weeks behind", c.WeeksBehind)
		if c.WeeksBehind == 1 {
			pace = "1 week behind"
		}
	}
	return fmt.Sprintf("Course week %d of %d (%s): %s. Words %d of %d.", c.Week, c.TotalWeeks, pace, c.Situation, c.WordsAdded, c.WordsTarget)
}

func endText(o EndOut) string {
	s := o.Saved
	text := fmt.Sprintf("Saved: %d new words, %d already known, %d reviews, %d mistakes", s.WordsAdded, s.WordsKnown, s.Reviews, s.Mistakes)
	if s.Duplicates > 0 {
		text += fmt.Sprintf(" (%d duplicates ignored)", s.Duplicates)
	}
	text += fmt.Sprintf(". Lesson of %d minutes on %s. Streak %d (longest %d). Due tomorrow: %d.",
		o.Session.Minutes, o.Session.LocalDate, o.Streak.Current, o.Streak.Longest, o.DueTomorrow)
	if len(o.Unknown) > 0 {
		text += " Not in the word list: " + strings.Join(o.Unknown, ", ") + "."
	}
	if c := o.Course; c != nil && c.NextUnit != nil {
		text += fmt.Sprintf(" Unit completed; next is week %d: %s.", c.NextUnit.Week, c.NextUnit.Situation)
	} else if c != nil {
		text += " Unit completed; that was the last week of the plan."
	}
	return text
}
