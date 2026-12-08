package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

func mistakeSuite(t *testing.T, open func(*testing.T) store.DB) {
	for name, f := range map[string]func(*testing.T, store.DB){
		"log and fix":             mistakesLogAndFix,
		"twice in one lesson":     mistakesTwiceInALesson,
		"first error needs words": mistakesNeedDescription,
		"focus in the bundle":     mistakesInBundle,
		"in end_session":          mistakesInEnd,
		"same error twice":        mistakesSameErrorTwice,
		"fix needs three days":    mistakesNeedThreeDays,
		"local midnight":          mistakesLocalMidnight,
	} {
		t.Run(name, func(t *testing.T) { f(t, open(t)) })
	}
}

func TestMistakes(t *testing.T) { mistakeSuite(t, func(*testing.T) store.DB { return memstore.New() }) }

var niDe = MistakeInput{PatternKey: "particle-ni-vs-de", Category: "particle", Description: "Uses に instead of で for the place of an action",
	Wrong: "学校に勉強します", Right: "学校で勉強します"}

func logM(t *testing.T, l *Lessons, u store.User, items ...MistakeInput) []MistakeResult {
	t.Helper()
	got, err := l.LogMistakes(context.Background(), u.ID, "", items)
	if err != nil {
		t.Fatal(err)
	}
	return got.Results
}

func mistakesLogAndFix(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	if r := logM(t, l, u, niDe); r[0].Changed != "new" || r[0].Errors != 1 || r[0].Status != "active" {
		t.Fatalf("%+v", r)
	}
	use := MistakeInput{PatternKey: niDe.PatternKey, Category: "particle", Kind: "correct_use"}
	var last []MistakeResult
	for range 3 {
		clk.add(24 * time.Hour) // a correct use counts once per day, so three days
		last = logM(t, l, u, use)
	}
	if last[0].Changed != "fixed" || last[0].Status != "fixed" {
		t.Errorf("three correct uses: %+v", last)
	}
	clk.add(time.Minute)
	if r := logM(t, l, u, niDe); r[0].Changed != "relapsed" || r[0].Errors != 2 {
		t.Errorf("relapse: %+v", r)
	}
	if r := logM(t, l, u, MistakeInput{PatternKey: "never-logged", Category: "other", Kind: "correct_use"}); r[0].Changed != "ignored" {
		t.Errorf("unknown correct use: %+v", r)
	}
}

// PRD AC-8.4: the same mistake twice in a lesson is one pattern with count 2.
func mistakesTwiceInALesson(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	second := niDe
	second.Description = ""  // known by then
	second.Wrong = "公園に遊びます" // a different sentence; the same one would count once
	r := logM(t, l, u, niDe, second)
	if len(r) != 2 || r[1].Errors != 2 || r[1].Changed != "updated" {
		t.Errorf("%+v", r)
	}
	b, _ := l.Start(context.Background(), u.ID, "text", nil)
	if len(b.FocusMistakes) != 1 || b.FocusMistakes[0].Errors != 2 {
		t.Errorf("%+v", b.FocusMistakes)
	}
}

func mistakesNeedDescription(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	r := logM(t, l, u, MistakeInput{PatternKey: "no-description", Category: "other"}, niDe)
	if r[0].Problem == "" || r[1].Changed != "new" {
		t.Errorf("one bad item must not stop the others: %+v", r)
	}
}

func mistakesInBundle(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	logM(t, l, u, niDe)
	clk.add(time.Minute)
	logM(t, l, u, MistakeInput{PatternKey: "ga-with-suki", Category: "particle", Description: "を with 好き", Wrong: "コーヒーを好き", Right: "コーヒーが好き"})
	b, err := l.Start(context.Background(), u.ID, "text", nil)
	if err != nil || len(b.FocusMistakes) != 2 || b.FocusMistakes[0].Key != "ga-with-suki" || len(b.KnownPatternKeys) != 2 {
		t.Errorf("%+v %+v %v", b.FocusMistakes, b.KnownPatternKeys, err)
	}
}

func mistakesInEnd(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	clk.add(10 * time.Minute)
	in := lessonInput("")
	in.Mistakes = []MistakeInput{niDe}
	e, err := l.End(context.Background(), u.ID, in)
	if err != nil || e.Saved.Mistakes != 1 || len(e.Mistakes) != 1 {
		t.Fatalf("%+v %v", e, err)
	}
	clk.add(time.Minute)
	again, err := l.End(context.Background(), u.ID, in) // a retry saves nothing twice
	if err != nil || again.Mistakes[0].Errors != 1 || again.Saved.Mistakes != 0 {
		t.Errorf("%+v %v", again, err)
	}
	bad := lessonInput("")
	bad.Mistakes = []MistakeInput{{PatternKey: "x", Category: "other", Description: strings.Repeat("a", 3), Wrong: "a\x00"}}
	if _, err := l.End(context.Background(), u.ID, bad); err == nil {
		t.Error("NUL accepted")
	}
}

func correctUse() MistakeInput {
	return MistakeInput{PatternKey: niDe.PatternKey, Category: "particle", Kind: "correct_use"}
}

// AC-8.2: three correct uses in one sitting do not fix a pattern; they count as one.
func mistakesNeedThreeDays(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	logM(t, l, u, niDe)
	r := logM(t, l, u, correctUse(), correctUse(), correctUse())
	if r[2].Changed == "fixed" || r[2].Streak != 1 || r[2].Status != "improving" {
		t.Fatalf("one lesson, one day: %+v", r)
	}
	clk.add(24 * time.Hour)
	if r := logM(t, l, u, correctUse()); r[0].Streak != 2 || r[0].Changed == "fixed" {
		t.Fatalf("second day: %+v", r)
	}
	clk.add(24 * time.Hour)
	if r := logM(t, l, u, correctUse(), correctUse()); r[0].Changed != "fixed" || r[1].Streak != 3 {
		t.Fatalf("third day: %+v", r)
	}
}

// The learner's day, not the UTC day: 23:50 and 00:10 in Kolkata are two days one UTC day apart.
func mistakesLocalMidnight(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	logM(t, l, u, niDe)
	clk.set("2026-12-08T23:50:00")
	logM(t, l, u, correctUse())
	if _, err := l.Sessions.End(context.Background(), u.ID, "", nil); err != nil {
		t.Fatal(err)
	}
	clk.set("2026-12-09T00:10:00")
	if r := logM(t, l, u, correctUse()); r[0].Streak != 2 {
		t.Errorf("next local day: %+v", r)
	}
}

// An error logged mid-lesson and sent again in end_session is one error, not two. The same
// pattern with another wrong sentence, or in another lesson, still counts.
func mistakesSameErrorTwice(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, db)
	if r := logM(t, l, u, niDe); r[0].Changed != "new" || r[0].Errors != 1 {
		t.Fatalf("%+v", r)
	}
	// The same wrong sentence, written with different spacing and punctuation, is the same error.
	again := niDe
	again.Wrong = " 学校に勉強します。"
	if r := logM(t, l, u, again); r[0].Changed != "ignored" || r[0].Problem != "already saved in this lesson" || r[0].Errors != 1 {
		t.Errorf("repeat: %+v", r)
	}
	clk.add(time.Minute)
	other := niDe
	other.Wrong = "図書館に勉強します"
	in := lessonInput("")
	in.Mistakes = []MistakeInput{niDe, other}
	e, err := l.End(ctx, u.ID, in)
	if err != nil || len(e.Mistakes) != 2 {
		t.Fatalf("%+v %v", e, err)
	}
	if e.Mistakes[0].Changed != "ignored" || e.Mistakes[0].Problem != "already saved in this lesson" || e.Mistakes[0].Errors != 1 {
		t.Errorf("end_session repeat: %+v", e.Mistakes[0])
	}
	if e.Mistakes[1].Changed != "updated" || e.Mistakes[1].Errors != 2 || e.Saved.Mistakes != 1 {
		t.Errorf("a different sentence must count: %+v saved %d", e.Mistakes[1], e.Saved.Mistakes)
	}
	// A new lesson starts fresh: the same sentence counts again.
	clk.add(time.Hour)
	if r := logM(t, l, u, niDe); r[0].Changed != "updated" || r[0].Errors != 3 {
		t.Errorf("next lesson: %+v", r)
	}
}
