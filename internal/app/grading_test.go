package app

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/thisizaro/kioku/internal/srs"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

// Claude grades its own lessons. When nearly everything is "recalled" the grades are probably
// too generous, so start_session says so: at least 20 graded reviews and more than 95 % recalled
// without help.
func TestGradingWarning(t *testing.T) {
	for name, tt := range map[string]struct {
		count, recalled, hinted int
		want                    string
	}{
		"19 reviews, all recalled":      {19, 19, 0, ""},
		"20 reviews, all recalled":      {20, 20, 0, "Grading check: 100% of reviews in 14 days were recalled without help; grade strictly."},
		"20 reviews, exactly 95%":       {20, 19, 1, ""},
		"21 reviews, 95.2%":             {21, 20, 1, "Grading check: 95% of reviews in 14 days were recalled without help; grade strictly."},
		"25 reviews, 96%":               {25, 24, 1, "Grading check: 96% of reviews in 14 days were recalled without help; grade strictly."},
		"hinted does not count":         {40, 30, 10, ""},
		"100 reviews, 95 recalled":      {100, 95, 5, ""},
		"100 reviews, 96 recalled":      {100, 96, 4, "Grading check: 96% of reviews in 14 days were recalled without help; grade strictly."},
		"no reviews":                    {0, 0, 0, ""},
		"many reviews, many failures":   {50, 20, 5, ""},
		"19 reviews, all, but 1 failed": {19, 18, 0, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := gradingWarning(store.ReviewTally{Count: tt.count, Recalled: tt.recalled, Hinted: tt.hinted}); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}

// The count covers the last 14 local days, today included, and nothing older.
func TestStartGradingWarningWindow(t *testing.T) {
	ctx := context.Background()
	db := memstore.New()
	u := storetest.NewUser("Grader")
	if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		return tx.CreateProfile(ctx, u.ID)
	}); err != nil {
		t.Fatal(err)
	}
	clk := &clockAt{}
	l := NewLessons(db, clk, srs.NewScheduler())
	var words []WordInput
	var reviews []ReviewInput
	for i := range 20 {
		w := fmt.Sprintf("語%d", i)
		words = append(words, WordInput{Word: w, Reading: "ご", Meaning: "m"})
		reviews = append(reviews, ReviewInput{Word: w, Result: "recalled"})
	}
	clk.set("2026-12-01T19:00:00")
	if _, err := l.Words.Add(ctx, u.ID, "", words); err != nil {
		t.Fatal(err)
	}
	if _, err := l.Sessions.End(ctx, u.ID, "", nil); err != nil {
		t.Fatal(err)
	}
	clk.set("2026-12-02T19:00:00")
	if r, err := l.Reviews.Record(ctx, u.ID, "", reviews); err != nil || len(r.Done) != 20 {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := l.Sessions.End(ctx, u.ID, "", nil); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		now  string
		warn bool
	}{{"2026-12-03T08:00:00", true}, {"2026-12-15T08:00:00", true}, {"2026-12-16T08:00:00", false}} {
		clk.set(tt.now)
		b, err := l.Start(ctx, u.ID, "text", nil)
		if err != nil {
			t.Fatal(err)
		}
		if got := strings.HasPrefix(b.GradingWarning, "Grading check: 100%"); got != tt.warn {
			t.Errorf("%s: warning %q, want one: %v", tt.now, b.GradingWarning, tt.warn)
		}
		if _, err := l.Sessions.End(ctx, u.ID, "", nil); err != nil {
			t.Fatal(err)
		}
	}
}

// Claude sometimes grades without asking for the learner's answer, so the grade has no evidence.
// With at least 20 graded reviews and fewer than 50 % carrying an answer, start_session says so.
func TestEvidenceWarning(t *testing.T) {
	const msg = "Evidence check: only %d%% of reviews in 14 days included the learner's answer; send answer with every review."
	for name, tt := range map[string]struct {
		count, answered int
		want            string
	}{
		"19 reviews, none answered": {19, 0, ""},
		"20 reviews, none answered": {20, 0, fmt.Sprintf(msg, 0)},
		"20 reviews, 9 answered":    {20, 9, fmt.Sprintf(msg, 45)},
		"20 reviews, 10 answered":   {20, 10, ""},
		"100 reviews, 49 answered":  {100, 49, fmt.Sprintf(msg, 49)},
		"100 reviews, 50 answered":  {100, 50, ""},
		"no reviews":                {0, 0, ""},
		"all answered":              {30, 30, ""},
	} {
		t.Run(name, func(t *testing.T) {
			if got := evidenceWarning(store.ReviewTally{Count: tt.count, Answered: tt.answered}); got != tt.want {
				t.Errorf("got %q, want %q", got, tt.want)
			}
		})
	}
}
