package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/store/memstore"
)

// ARCHITECTURE 16.3 "end_session twice is idempotent" and instructions.md "A retry never saves
// anything twice". M2 adds mistakes and profile_updates to end_session, and a retry inside the
// 10-minute retry window applies both a second time.
func TestM2Fix_EndSessionRetryReappliesMistakesAndNotes(t *testing.T) {
	for name, tc := range map[string]struct {
		mistakes []MistakeInput
		check    func(t *testing.T, first, again Ended, b Bundle)
	}{
		"error counted twice": {
			mistakes: []MistakeInput{niDe},
			check: func(t *testing.T, first, again Ended, b Bundle) {
				if again.Mistakes[0].Errors != first.Mistakes[0].Errors {
					t.Errorf("retry changed error count: first %d, retry %d", first.Mistakes[0].Errors, again.Mistakes[0].Errors)
				}
				if len(b.FocusMistakes) != 1 || b.FocusMistakes[0].Errors != 1 {
					t.Errorf("focus after retry: %+v, want errors 1", b.FocusMistakes)
				}
			},
		},
		"teaching note appended twice": {
			check: func(t *testing.T, _, _ Ended, b Bundle) {
				if n := strings.Count(b.Learner.TeachingNotes, "Likes anime examples."); n != 1 {
					t.Errorf("note appears %d times after a retry: %q", n, b.Learner.TeachingNotes)
				}
			},
		},
	} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			l, clk, u := seededLearner(t, memstore.New())
			clk.add(10 * time.Minute)
			in := lessonInput("")
			in.Mistakes = tc.mistakes
			in.Profile = &ProfilePatch{TeachingNotesAppend: str("Likes anime examples.")}
			first, err := l.End(ctx, u.ID, in)
			if err != nil {
				t.Fatal(err)
			}
			clk.add(time.Minute) // inside the retry window: the same lesson
			again, err := l.End(ctx, u.ID, in)
			if err != nil {
				t.Fatal(err)
			}
			if again.SessionID != first.SessionID {
				t.Fatalf("retry reached another session")
			}
			clk.add(time.Hour)
			b, err := l.Start(ctx, u.ID, "text", nil)
			if err != nil {
				t.Fatal(err)
			}
			tc.check(t, first, again, b)
		})
	}
}

// A retried end_session with two correct uses marks a pattern fixed after only two real uses
// (PRD AC-8.2 needs three in a row).
func TestM2Fix_EndSessionRetryFixesAPatternEarly(t *testing.T) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, memstore.New())
	logM(t, l, u, niDe)
	clk.add(10 * time.Minute)
	use := MistakeInput{PatternKey: niDe.PatternKey, Category: "particle", Kind: "correct_use"}
	in := lessonInput("")
	in.Mistakes = []MistakeInput{use, use}
	if _, err := l.End(ctx, u.ID, in); err != nil {
		t.Fatal(err)
	}
	clk.add(time.Minute)
	again, err := l.End(ctx, u.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if last := again.Mistakes[len(again.Mistakes)-1]; last.Status == "fixed" {
		t.Errorf("two real correct uses, retried once, fixed the pattern: %+v", again.Mistakes)
	}
}
