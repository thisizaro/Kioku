package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

func reportSuite(t *testing.T, open func(*testing.T) store.DB) {
	for name, f := range map[string]func(*testing.T, store.DB){
		"tally":    reportTally,
		"one day":  reportOneDay,
		"answers":  reportAnswers,
		"spread":   reportSpread,
		"no users": reportNoUsers,
	} {
		t.Run(name, func(t *testing.T) { f(t, open(t)) })
	}
}

func TestWeeklyReport(t *testing.T) {
	reportSuite(t, func(*testing.T) store.DB { return memstore.New() })
}

// autoClosed adds a lesson that the server closed after the learner went quiet.
func autoClosed(t *testing.T, db store.DB, u store.User, start string, minutes int) {
	t.Helper()
	at := ist(start)
	loc, _ := domain.Location(u.Timezone)
	s := store.Session{ID: uuid.New(), UserID: u.ID, Status: store.SessionOpen, Mode: "text", StartedAt: at, LastActivityAt: at,
		LocalDate: domain.LocalDate(at, loc)}
	err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateSession(ctx, s); err != nil {
			return err
		}
		return tx.EndSession(ctx, s.ID, store.SessionAutoClosed, at.Add(time.Duration(minutes)*time.Minute), minutes)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func reportTally(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	autoClosed(t, db, u, "2026-12-06T10:00:00", 5)
	autoClosed(t, db, u, "2026-11-20T10:00:00", 30) // before the window
	got, err := WeeklyReport(context.Background(), db, clk.Now(), 7)
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	r := got[0]
	if r.User.ID != u.ID || r.From.String() != "2026-12-03" || r.To.String() != "2026-12-09" {
		t.Errorf("who and range: %+v", r)
	}
	if r.Finished != 3 || r.Saved != 2 || r.AutoClosed != 1 || r.Minutes != 20+25+5 {
		t.Errorf("lessons: %+v", r)
	}
	if r.WordsAdded != 4 || r.Reviews != 2 || r.OpenMistakes != 0 {
		t.Errorf("words, reviews, mistakes: %+v", r)
	}
	// The report covers the same days as get_progress for the same length.
	p, err := l.Progress(context.Background(), u.ID, 7)
	if err != nil || p.From != r.From || p.To != r.To || p.Sessions != r.Finished || p.Minutes != r.Minutes ||
		p.Words.AddedSince != r.WordsAdded || p.Reviews != r.Reviews {
		t.Errorf("progress %+v disagrees with the report %+v (%v)", p, r, err)
	}
}

// The report shows up to 5 of the newest reviews in the window that kept the learner's answer,
// so the learner can check Claude's grades.
func reportAnswers(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, db)
	words := []string{"一", "二", "三", "四", "五", "六", "七"}
	var in []WordInput
	for _, w := range words {
		in = append(in, WordInput{Word: w, Reading: "いち", Meaning: "m"})
	}
	clk.set("2026-12-01T19:00:00")
	if _, err := l.Words.Add(ctx, u.ID, "", in); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Sessions.End(ctx, u.ID, "", nil); err != nil {
		t.Fatal(err)
	}
	// One review per day from 2026-12-02: the first is before the 7-day window, the fourth has no answer.
	for i, w := range words {
		clk.set("2026-12-0" + string(rune('2'+i)) + "T19:00:00")
		answer := "答え" + w
		if i == 3 {
			answer = ""
		}
		res := []string{"recalled", "recalled_with_hint", "failed"}[i%3]
		if _, err := l.Reviews.Record(ctx, u.ID, "", []ReviewInput{{Word: w, Result: res, Answer: answer}}); err != nil {
			t.Fatal(err)
		}
		if _, err := l.Sessions.End(ctx, u.ID, "", nil); err != nil {
			t.Fatal(err)
		}
	}
	clk.set("2026-12-09T20:00:00")
	got, err := WeeklyReport(ctx, db, clk.Now(), 7)
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	want := []ReportAnswer{{"七", "答え七", "recalled"}, {"六", "答え六", "failed"}, {"五", "答え五", "recalled_with_hint"},
		{"三", "答え三", "failed"}, {"二", "答え二", "recalled_with_hint"}}
	if !slices.Equal(got[0].Answers, want) {
		t.Errorf("answers %+v, want %+v", got[0].Answers, want)
	}
	// A shorter window drops the older ones.
	for days, n := range map[int]int{2: 1, 1: 0} {
		short, err := WeeklyReport(ctx, db, clk.Now(), days)
		if err != nil || len(short) != 1 || len(short[0].Answers) != n {
			t.Errorf("%d-day window: %+v %v", days, short, err)
		}
	}
}

func reportOneDay(t *testing.T, db store.DB) {
	_, clk, _ := seededLearner(t, db)
	got, err := WeeklyReport(context.Background(), db, clk.Now(), 1)
	if err != nil || len(got) != 1 || got[0].From != got[0].To || got[0].Finished != 0 || got[0].WordsAdded != 0 {
		t.Errorf("%+v %v", got, err)
	}
}

func reportNoUsers(t *testing.T, db store.DB) {
	got, err := WeeklyReport(context.Background(), db, time.Now(), 7)
	if err != nil || len(got) != 0 {
		t.Errorf("%+v %v", got, err)
	}
}

// Five answers from one long lesson would say nothing about the others. The sample takes the
// newest answer of each lesson first (newest lessons first), then fills up newest-first, and the
// report counts how many reviews carried an answer at all.
func reportSpread(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, db)
	words := []string{"一", "二", "三", "四", "五", "六", "七", "八"}
	var in []WordInput
	for _, w := range words {
		in = append(in, WordInput{Word: w, Reading: "いち", Meaning: "m"})
	}
	clk.set("2026-12-01T19:00:00")
	if _, err := l.Words.Add(ctx, u.ID, "", in); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Sessions.End(ctx, u.ID, "", nil); err != nil {
		t.Fatal(err)
	}
	// Three lessons: A has four answered reviews, B two, C one answered and one without an answer.
	for _, r := range []struct {
		at, word string
		answered bool
		endAfter bool
	}{
		{"2026-12-03T10:00:00", "一", true, false}, {"2026-12-03T10:05:00", "二", true, false},
		{"2026-12-03T10:10:00", "三", true, false}, {"2026-12-03T10:15:00", "四", true, true},
		{"2026-12-04T10:00:00", "五", true, false}, {"2026-12-04T10:05:00", "六", true, true},
		{"2026-12-05T10:00:00", "七", true, false}, {"2026-12-05T10:05:00", "八", false, true},
	} {
		clk.set(r.at)
		answer := ""
		if r.answered {
			answer = "答え" + r.word
		}
		if _, err := l.Reviews.Record(ctx, u.ID, "", []ReviewInput{{Word: r.word, Result: "recalled", Answer: answer}}); err != nil {
			t.Fatal(err)
		}
		if r.endAfter {
			if _, err := l.Sessions.End(ctx, u.ID, "", nil); err != nil {
				t.Fatal(err)
			}
		}
	}
	clk.set("2026-12-09T20:00:00")
	got, err := WeeklyReport(ctx, db, clk.Now(), 7)
	if err != nil || len(got) != 1 {
		t.Fatalf("%v %v", got, err)
	}
	var words5 []string
	for _, a := range got[0].Answers {
		words5 = append(words5, a.Word)
	}
	// Newest of C, B and A first, then the newest of what is left: 五 and 三.
	if want := []string{"七", "六", "四", "五", "三"}; !slices.Equal(words5, want) {
		t.Errorf("sample %v, want %v", words5, want)
	}
	if got[0].Reviews != 10 || got[0].Answered != 7 { // 2 reviews come from seededLearner
		t.Errorf("reviews %d answered %d, want 10 and 7", got[0].Reviews, got[0].Answered)
	}
}
