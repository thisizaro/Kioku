package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/srs"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
	"github.com/thisizaro/kioku/internal/store/storetest"
)

// QA probes for M2 (ARCHITECTURE 8.8, 8.9, 9.5, 16.3; PRD AC-6.1, AC-7.1, AC-7.2, AC-8.1 to AC-8.3).
func qaM2Suite(t *testing.T, open func(*testing.T) store.DB) {
	for name, f := range map[string]func(*testing.T, store.DB){
		"cross-user isolation":         qaMistakesCrossUser,
		"focus order and limit":        qaFocusOrder,
		"end_session rollback":         qaEndRollsBackLearnerModel,
		"note dates at IST midnight":   qaNoteDateAtISTMidnight,
		"profile limits":               qaProfileLimits,
		"onboarded_at set once":        qaOnboardedOnce,
		"same key twice in one call":   qaSameKeyInOneCall,
		"end_session counts and skips": qaEndCountsOnlyValid,
	} {
		t.Run(name, func(t *testing.T) { f(t, open(t)) })
	}
}

func TestQAM2LearnerModel(t *testing.T) {
	qaM2Suite(t, func(*testing.T) store.DB { return memstore.New() })
}

func qaSecondLearner(t *testing.T, db store.DB) store.User {
	t.Helper()
	u := storetest.NewUser("Other")
	if err := db.InTx(context.Background(), func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		return tx.CreateProfile(ctx, u.ID)
	}); err != nil {
		t.Fatal(err)
	}
	return u
}

func qaMistakesCrossUser(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, a := seededLearner(t, db)
	b := qaSecondLearner(t, db)
	gotA, err := l.LogMistakes(ctx, a.ID, "", []MistakeInput{niDe})
	if err != nil {
		t.Fatal(err)
	}
	clk.add(time.Minute)
	bs := niDe
	bs.Description = "B's own description"
	bs2 := bs
	bs2.Wrong = "公園に遊びます" // the same sentence twice in one lesson would count once
	gotB, err := l.LogMistakes(ctx, b.ID, "", []MistakeInput{bs, bs2})
	if err != nil {
		t.Fatal(err)
	}
	if gotB.Results[0].Changed != "new" || gotB.Results[1].Errors != 2 {
		t.Errorf("B's first log of a key A already has must be new: %+v", gotB.Results)
	}
	// No IDOR through session_id: B can't write into A's lesson.
	if _, err := l.LogMistakes(ctx, b.ID, gotA.SessionID.String(), []MistakeInput{bs}); err == nil {
		t.Error("B logged a mistake into A's session")
	}
	clk.add(time.Minute)
	bundleA, err := l.Start(ctx, a.ID, "text", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(bundleA.FocusMistakes) != 1 || bundleA.FocusMistakes[0].Errors != 1 || bundleA.FocusMistakes[0].Description != niDe.Description {
		t.Errorf("A sees B's data: %+v", bundleA.FocusMistakes)
	}
	// B's profile change leaves A's profile alone.
	if _, err := l.UpdateProfile(ctx, b.ID, ProfilePatch{TeachingNotesAppend: str("B only"), InterestsAdd: []string{"golf"}}); err != nil {
		t.Fatal(err)
	}
	if res, _ := l.UpdateProfile(ctx, a.ID, ProfilePatch{}); strings.Contains(res.Learner.TeachingNotes, "B only") || slices.Contains(res.Learner.Interests, "golf") {
		t.Errorf("A got B's profile: %+v", res.Learner)
	}
}

func qaFocusOrder(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, db)
	mk := func(key string) MistakeInput {
		return MistakeInput{PatternKey: key, Category: "other", Description: "d " + key}
	}
	use := func(key string) MistakeInput {
		return MistakeInput{PatternKey: key, Category: "other", Kind: "correct_use"}
	}
	step := func(items ...MistakeInput) {
		t.Helper()
		clk.add(time.Minute)
		logM(t, l, u, items...)
	}
	step(mk("a-old-active"))
	step(mk("c-active"))
	step(mk("b-improving"))
	step(use("b-improving")) // improving and newer than c, still ranked after every active one
	step(mk("d-fixed"))
	step(use("d-fixed"))
	step(use("d-fixed"))
	step(use("d-fixed"))
	step(mk("x-one"), mk("y-two"), mk("y-two")) // same last_seen_at: more errors first
	clk.add(time.Hour)
	b, err := l.Start(ctx, u.ID, "text", nil)
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, f := range b.FocusMistakes {
		keys = append(keys, f.Key)
	}
	if want := []string{"y-two", "x-one", "c-active"}; !slices.Equal(keys, want) {
		t.Errorf("focus %v, want %v (active first, then last_seen_at DESC, then error_count DESC, limit 3)", keys, want)
	}
	if slices.Contains(b.KnownPatternKeys, "b-improving") == false {
		t.Errorf("known keys %v miss an improving pattern", b.KnownPatternKeys)
	}
}

// ARCHITECTURE 16.3: end_session is atomic. A failure after mistakes and the profile were
// written must leave neither behind.
func qaEndRollsBackLearnerModel(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, db)
	before, err := l.UpdateProfile(ctx, u.ID, ProfilePatch{})
	if err != nil {
		t.Fatal(err)
	}
	clk.add(10 * time.Minute)
	broken := NewLessons(&faultyDB{DB: db, fail: "EndSession"}, clk, srs.NewScheduler())
	in := lessonInput("")
	in.Mistakes = []MistakeInput{niDe}
	in.Profile = &ProfilePatch{TeachingNotesAppend: str("must roll back"), InterestsAdd: []string{"rollback"},
		Name: str("Rolled Back"), Timezone: str("America/New_York"), Level: str("beginner"), Goal: str("g")}
	if _, err := broken.End(ctx, u.ID, in); !errors.Is(err, errInjected) {
		t.Fatalf("want the injected failure, got %v", err)
	}
	after, err := l.UpdateProfile(ctx, u.ID, ProfilePatch{})
	if err != nil {
		t.Fatal(err)
	}
	if after.Learner.TeachingNotes != before.Learner.TeachingNotes || slices.Contains(after.Learner.Interests, "rollback") ||
		after.Learner.Name != before.Learner.Name || after.Learner.Level != before.Learner.Level {
		t.Errorf("profile survived a failed end_session: %+v", after.Learner)
	}
	b, err := l.Start(ctx, u.ID, "text", nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.FocusMistakes) != 0 || len(b.KnownPatternKeys) != 0 || b.Today.Zone != "IST" {
		t.Errorf("mistakes or zone survived a failed end_session: %+v %v %s", b.FocusMistakes, b.KnownPatternKeys, b.Today.Zone)
	}
}

// ARCHITECTURE 9.7: 23:50 IST and 00:10 IST are different local days though both are on the
// same UTC date. Appended notes carry the learner's date.
func qaNoteDateAtISTMidnight(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	clk.set("2026-12-09T23:50:00")
	update(t, l, u, ProfilePatch{TeachingNotesAppend: str("late")})
	clk.set("2026-12-10T00:10:00")
	got := update(t, l, u, ProfilePatch{TeachingNotesAppend: str("early")})
	if want := "- 2026-12-09: late\n- 2026-12-10: early"; got.TeachingNotes != want {
		t.Errorf("%q, want %q", got.TeachingNotes, want)
	}
}

func qaProfileLimits(t *testing.T, db store.DB) {
	ctx := context.Background()
	many := func(n, size int) []string {
		out := make([]string, n)
		for i := range out {
			out[i] = strings.Repeat("あ", size-2) + string(rune('A'+i/26)) + string(rune('a'+i%26))
		}
		return out
	}
	for _, c := range []struct {
		name string
		p    ProfilePatch
		ok   bool
	}{
		{"replace 2000", ProfilePatch{TeachingNotesReplace: str(strings.Repeat("あ", 2000))}, true},
		{"replace 2001", ProfilePatch{TeachingNotesReplace: str(strings.Repeat("あ", 2001))}, false},
		{"append 400", ProfilePatch{TeachingNotesAppend: str(strings.Repeat("あ", 400))}, true},
		{"append 401", ProfilePatch{TeachingNotesAppend: str(strings.Repeat("あ", 401))}, false},
		{"append blank", ProfilePatch{TeachingNotesAppend: str("   ")}, false},
		{"20 interests", ProfilePatch{InterestsAdd: many(20, 60)}, true},
		{"21 interests", ProfilePatch{InterestsAdd: many(21, 10)}, false},
		{"interest 61", ProfilePatch{InterestsAdd: many(1, 61)}, false},
		{"quirk 120", ProfilePatch{QuirksAdd: many(1, 120)}, true},
		{"quirk 121", ProfilePatch{QuirksAdd: many(1, 121)}, false},
		{"name 80", ProfilePatch{Name: str(strings.Repeat("名", 80))}, true},
		{"name 81", ProfilePatch{Name: str(strings.Repeat("名", 81))}, false},
		{"goal 121", ProfilePatch{Goal: str(strings.Repeat("g", 121))}, false},
		{"caps 0", ProfilePatch{ReviewCapText: ptr(0), ReviewCapVoice: ptr(0)}, true},
		{"caps max", ProfilePatch{ReviewCapText: ptr(40), ReviewCapVoice: ptr(30)}, true},
		{"cap -1", ProfilePatch{ReviewCapText: ptr(-1)}, false},
		{"zone empty", ProfilePatch{Timezone: str("")}, false},
		{"zone Local", ProfilePatch{Timezone: str("Local")}, false},
		{"zone path", ProfilePatch{Timezone: str("../../../etc/passwd")}, false},
		{"zone UTC", ProfilePatch{Timezone: str("UTC")}, true},
		{"deadline 2027-02-30", ProfilePatch{GoalDeadline: str("2027-02-30")}, false},
		{"deadline clear", ProfilePatch{GoalDeadline: str("")}, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			l, _, u := seededLearner(t, db)
			_, err := l.UpdateProfile(ctx, u.ID, c.p)
			var k *domain.KiokuError
			if c.ok && err != nil {
				t.Errorf("rejected: %v", err)
			}
			if !c.ok && !errors.As(err, &k) {
				t.Errorf("want a field error, got %v", err)
			}
		})
	}
	// The 21st interest across two calls is refused, and the list is unchanged.
	l, _, u := seededLearner(t, db)
	update(t, l, u, ProfilePatch{InterestsAdd: many(20, 5)})
	if _, err := l.UpdateProfile(ctx, u.ID, ProfilePatch{InterestsAdd: []string{"one more"}}); err == nil {
		t.Error("21st interest accepted")
	}
	if got := update(t, l, u, ProfilePatch{}); len(got.Interests) != 20 {
		t.Errorf("%d interests", len(got.Interests))
	}
}

func qaOnboardedOnce(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, db)
	onboarded := func() time.Time {
		var at time.Time
		if err := db.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
			p, err := tx.Profile(ctx, u.ID)
			at = p.OnboardedAt
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return at
	}
	update(t, l, u, ProfilePatch{Level: str("beginner"), Goal: str("basic conversation")})
	first := onboarded()
	if first.IsZero() {
		t.Fatal("onboarded_at not set")
	}
	clk.add(24 * time.Hour)
	update(t, l, u, ProfilePatch{Goal: str("JLPT N5")})
	if got := onboarded(); !got.Equal(first) {
		t.Errorf("onboarded_at moved from %v to %v", first, got)
	}
}

func qaSameKeyInOneCall(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	use := MistakeInput{PatternKey: niDe.PatternKey, Category: "particle", Kind: "correct_use"}
	r := logM(t, l, u, use, niDe, use)
	if r[0].Changed != "ignored" || r[1].Changed != "new" || r[2].Status != "improving" || r[2].Streak != 1 || r[2].Errors != 1 {
		t.Errorf("%+v", r)
	}
}

func qaEndCountsOnlyValid(t *testing.T, db store.DB) {
	ctx := context.Background()
	l, clk, u := seededLearner(t, db)
	clk.add(10 * time.Minute)
	in := lessonInput("")
	in.Mistakes = []MistakeInput{
		{PatternKey: "no-description", Category: "other"},
		{PatternKey: "never-logged", Category: "other", Kind: "correct_use"},
		niDe,
	}
	e, err := l.End(ctx, u.ID, in)
	if err != nil {
		t.Fatal(err)
	}
	if e.Saved.Mistakes != 1 || len(e.Mistakes) != 3 || e.Mistakes[0].Changed != "invalid" || e.Mistakes[1].Changed != "ignored" {
		t.Errorf("%+v %+v", e.Saved, e.Mistakes)
	}
}
