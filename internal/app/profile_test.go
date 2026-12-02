package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
	"github.com/thisizaro/kioku/internal/store/memstore"
)

func str(s string) *string { return &s }

func profileSuite(t *testing.T, open func(*testing.T) store.DB) {
	for name, f := range map[string]func(*testing.T, store.DB){
		"onboarding":     profileOnboarding,
		"teaching notes": profileNotes,
		"lists":          profileLists,
		"rejects":        profileRejects,
		"time zone":      profileTimeZone,
		"in end_session": profileInEnd,
	} {
		t.Run(name, func(t *testing.T) { f(t, open(t)) })
	}
}

func TestProfile(t *testing.T) { profileSuite(t, func(*testing.T) store.DB { return memstore.New() }) }

func update(t *testing.T, l *Lessons, u store.User, p ProfilePatch) Learner {
	t.Helper()
	got, err := l.UpdateProfile(context.Background(), u.ID, p)
	if err != nil {
		t.Fatal(err)
	}
	return got.Learner
}

func profileOnboarding(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	got, err := l.UpdateProfile(context.Background(), u.ID, ProfilePatch{Level: str("beginner")})
	if err != nil || !got.OnboardingNeeded {
		t.Fatalf("level alone: %+v %v", got, err)
	}
	got, err = l.UpdateProfile(context.Background(), u.ID, ProfilePatch{Goal: str("basic conversation"), GoalDeadline: str("2027-03-01"), Romaji: new(bool)})
	if err != nil || got.OnboardingNeeded || got.Learner.Romaji || got.Learner.DaysLeft != 82 {
		t.Fatalf("level and goal: %+v %v", got, err)
	}
	b, _ := l.Start(context.Background(), u.ID, "text", nil)
	if b.OnboardingNeeded || b.Learner.Level != "beginner" {
		t.Errorf("bundle %+v", b.Learner)
	}
}

func profileNotes(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	update(t, l, u, ProfilePatch{TeachingNotesAppend: str("Keep questions short.")})
	update(t, l, u, ProfilePatch{TeachingNotesAppend: str("Gloss each new word.")})
	got := update(t, l, u, ProfilePatch{})
	if got.TeachingNotes != "- 2026-12-09: Keep questions short.\n- 2026-12-09: Gloss each new word." {
		t.Errorf("%q", got.TeachingNotes)
	}
	for range 5 {
		if _, err := l.UpdateProfile(context.Background(), u.ID, ProfilePatch{TeachingNotesAppend: str(strings.Repeat("あ", 400))}); err != nil {
			var k *domain.KiokuError
			if !errors.As(err, &k) || !strings.Contains(k.Message, "teaching_notes_replace") {
				t.Fatalf("over 2000: %v", err)
			}
			got = update(t, l, u, ProfilePatch{TeachingNotesReplace: str("Short questions, gloss new words.")})
			if got.TeachingNotes != "Short questions, gloss new words." {
				t.Errorf("replace: %q", got.TeachingNotes)
			}
			return
		}
	}
	t.Error("notes grew past 2000 characters")
}

func profileLists(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	update(t, l, u, ProfilePatch{InterestsAdd: []string{"Naruto", "coding", "Naruto"}, QuirksAdd: []string{`"Asta" is heard as "ashita"`}})
	got := update(t, l, u, ProfilePatch{InterestsAdd: []string{"Dr. Stone"}, InterestsRemove: []string{"coding", "absent"}})
	if !slices.Equal(got.Interests, []string{"Naruto", "Dr. Stone"}) || len(got.Quirks) != 1 {
		t.Errorf("%+v", got)
	}
}

func profileRejects(t *testing.T, db store.DB) {
	l, _, u := seededLearner(t, db)
	for name, p := range map[string]ProfilePatch{
		"level":      {Level: str("expert")},
		"deadline":   {GoalDeadline: str("next March")},
		"zone":       {Timezone: str("Mars/Olympus")},
		"both notes": {TeachingNotesAppend: str("a"), TeachingNotesReplace: str("b")},
		"text cap":   {ReviewCapText: ptr(41)},
		"voice cap":  {ReviewCapVoice: ptr(31)},
		"empty name": {Name: str(" ")},
		"NUL":        {Goal: str("a\x00")},
	} {
		_, err := l.UpdateProfile(context.Background(), u.ID, p)
		var k *domain.KiokuError
		if !errors.As(err, &k) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func profileTimeZone(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	clk.set("2026-12-10T02:00:00") // 02:00 IST is still 12-09 in New York
	update(t, l, u, ProfilePatch{Timezone: str("America/New_York"), Name: str("Aranya D.")})
	b, err := l.Start(context.Background(), u.ID, "text", nil)
	if err != nil || b.Today.Date.String() != "2026-12-09" || b.Learner.Name != "Aranya D." {
		t.Errorf("%+v %v", b.Today, err)
	}
}

func profileInEnd(t *testing.T, db store.DB) {
	l, clk, u := seededLearner(t, db)
	clk.add(10 * time.Minute)
	in := lessonInput("")
	in.Profile = &ProfilePatch{InterestsAdd: []string{"Naruto"}, TeachingNotesAppend: str("Likes anime examples.")}
	if _, err := l.End(context.Background(), u.ID, in); err != nil {
		t.Fatal(err)
	}
	b, _ := l.Start(context.Background(), u.ID, "text", nil)
	if !slices.Contains(b.Learner.Interests, "Naruto") || !strings.Contains(b.Learner.TeachingNotes, "anime") {
		t.Errorf("%+v", b.Learner)
	}
	bad := lessonInput("")
	bad.Summary = "must not be saved"
	bad.Profile = &ProfilePatch{Timezone: str("Nowhere/Land")}
	if _, err := l.End(context.Background(), u.ID, bad); err == nil {
		t.Fatal("bad profile accepted")
	}
	if b, _ := l.Start(context.Background(), u.ID, "text", nil); b.LastSession != nil && b.LastSession.Summary == "must not be saved" {
		t.Error("a lesson was saved with a rejected profile update")
	}
}
