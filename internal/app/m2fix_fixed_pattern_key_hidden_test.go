package app

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/store/memstore"
)

// PRD AC-8.2: "a new error after that reopens it". Claude can only reopen a fixed pattern if
// it reuses the key, and the tool description tells it to take keys from known_pattern_keys.
// Fixed patterns are left out of that list, so a relapse is logged under a new key and the
// relapse count never moves.
func TestM2Fix_FixedPatternKeyStaysKnown(t *testing.T) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, memstore.New())
	logM(t, l, u, niDe)
	use := MistakeInput{PatternKey: niDe.PatternKey, Category: "particle", Kind: "correct_use"}
	for range 3 {
		clk.add(time.Minute)
		logM(t, l, u, use)
	}
	clk.add(time.Hour)
	b, err := l.Start(ctx, u.ID, "text", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(b.KnownPatternKeys, niDe.PatternKey) {
		t.Errorf("known_pattern_keys %v leaves out the fixed pattern %s, so a relapse can't be logged against it",
			b.KnownPatternKeys, niDe.PatternKey)
	}
}
