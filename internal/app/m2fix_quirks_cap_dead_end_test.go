package app

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

// DEC-0042 caps transcription quirks at 20, and the refusal says "remove some first", but
// ProfilePatch has no way to remove a quirk and the error names interests_add. Once a learner
// has 20 quirks, no new quirk can ever be saved, and any end_session carrying one is refused
// whole (the lesson is not saved) until Claude drops it. The fix also needs a removal field
// (for example transcription_quirks_remove); extend this test with it when it exists.
func TestM2Fix_QuirkCapNamesTheRightFieldAndCanBeCleared(t *testing.T) {
	ctx := context.Background()
	l, _, u := seededLearner(t, memstore.New())
	var quirks []string
	for i := range 20 {
		quirks = append(quirks, fmt.Sprintf("quirk %d", i))
	}
	update(t, l, u, ProfilePatch{QuirksAdd: quirks})
	_, err := l.UpdateProfile(ctx, u.ID, ProfilePatch{QuirksAdd: []string{"one more"}})
	var k *domain.KiokuError
	if !errors.As(err, &k) {
		t.Fatalf("21st quirk: %v", err)
	}
	if k.Field != "transcription_quirks_add" {
		t.Errorf("the refusal names %q, want transcription_quirks_add", k.Field)
	}
	got := update(t, l, u, ProfilePatch{QuirksRemove: []string{"quirk 0", "quirk 1"}, QuirksAdd: []string{"one more"}})
	if len(got.Quirks) != 19 || got.Quirks[18] != "one more" {
		t.Errorf("after removing two and adding one: %v", got.Quirks)
	}
}
