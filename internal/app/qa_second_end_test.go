package app

import (
	"context"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

// PLAN T1.9: "second call changes the summary only". A second end_session that sends only a
// new summary erases the next plan, good sentences and speaking metrics of the first.
func TestQA_SecondEndWipesNotes(t *testing.T) {
	ctx := context.Background()
	for name, db := range map[string]store.DB{"memstore": memstore.New()} {
		l, clk, u := seededLearner(t, db)
		b, err := l.Start(ctx, u.ID, "text", nil)
		if err != nil {
			t.Fatal(err)
		}
		clk.add(15 * time.Minute)
		if _, err := l.End(ctx, u.ID, lessonInput(b.SessionID.String())); err != nil {
			t.Fatal(err)
		}
		clk.add(time.Minute)
		if _, err := l.End(ctx, u.ID, EndInput{SessionID: b.SessionID.String(), Summary: "Talked about Naruto; also counters."}); err != nil {
			t.Fatal(err)
		}
		clk.add(24 * time.Hour)
		next, err := l.Start(ctx, u.ID, "text", nil)
		if err != nil || next.LastSession == nil {
			t.Fatal(err)
		}
		ls := next.LastSession
		if ls.Summary != "Talked about Naruto; also counters." {
			t.Errorf("%s: summary %q", name, ls.Summary)
		}
		if ls.NextPlan != "Practise 好き/嫌い." || len(ls.GoodSentences) != 1 || ls.EnglishSwitches != 2 || ls.LongestJPStretchMin != 4.5 {
			t.Errorf("%s: second call erased the first call's notes: %+v", name, ls)
		}
	}
}
