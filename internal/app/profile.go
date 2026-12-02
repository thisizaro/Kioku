package app

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
)

// ProfilePatch changes what Claude knows about the learner (ARCHITECTURE 8.9). Nil fields
// stay as they are.
type ProfilePatch struct {
	Name, Level, Goal, GoalDeadline, Timezone *string
	TeachingNotesAppend, TeachingNotesReplace *string
	Romaji                                    *bool
	InterestsAdd, InterestsRemove, QuirksAdd  []string
	QuirksRemove                              []string
	ReviewCapText, ReviewCapVoice             *int
}

// ProfileResult is the learner after an update.
type ProfileResult struct {
	Learner          Learner
	OnboardingNeeded bool
}

// Limits on the profile (ARCHITECTURE 8.9; the list caps are DEC-0042).
const (
	MaxTeachingNotes = 2000
	MaxNoteAppend    = 400
	maxListItems     = 20
	maxInterest      = 60
	maxQuirk         = 120
	MaxCapText       = 40
	MaxCapVoice      = 30
)

var levels = []string{"absolute_beginner", "beginner", "upper_beginner", "lower_intermediate", "intermediate"}

// UpdateProfile applies a patch and returns the learner as start_session shows it.
func (l *Lessons) UpdateProfile(ctx context.Context, userID uuid.UUID, patch ProfilePatch) (ProfileResult, error) {
	var out ProfileResult
	err := l.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return err
		}
		user, p, err := l.applyProfile(ctx, tx, user, patch)
		if err != nil {
			return err
		}
		loc, err := domain.Location(user.Timezone)
		if err != nil {
			return err
		}
		out = ProfileResult{Learner: learnerOf(user, p, domain.LocalDate(l.Clock.Now(), loc)), OnboardingNeeded: onboardingNeeded(p)}
		return nil
	})
	if err != nil {
		return ProfileResult{}, fmt.Errorf("update profile: %w", err)
	}
	return out, nil
}

func onboardingNeeded(p store.Profile) bool { return p.Level == "" || p.Goal == "" }

func learnerOf(u store.User, p store.Profile, today domain.Date) Learner {
	l := Learner{Name: u.DisplayName, Level: p.Level, Goal: p.Goal, NativeLanguage: p.NativeLanguage,
		GoalDeadline: p.GoalDeadline, Romaji: p.Romaji, Interests: p.Interests, Quirks: p.Quirks, TeachingNotes: p.TeachingNotes}
	if p.GoalDeadline != (domain.Date{}) {
		l.DaysLeft = p.GoalDeadline.Sub(today)
	}
	return l
}

func bad(field, msg string) error { return &domain.KiokuError{Field: field, Message: msg} }

func textField(field string, s *string, lo, hi int) error {
	if s == nil {
		return nil
	}
	if store.HasNUL(*s) {
		return bad(field, "contains a NUL character")
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(*s)); n < lo || n > hi {
		return bad(field, fmt.Sprintf("must be %d to %d characters", lo, hi))
	}
	return nil
}

func listField(field string, items []string, hi int) error {
	if len(items) > maxListItems {
		return bad(field, fmt.Sprintf("must have at most %d items", maxListItems))
	}
	for i, s := range items {
		if err := textField(fmt.Sprintf("%s[%d]", field, i), &s, 1, hi); err != nil {
			return err
		}
	}
	return nil
}

func (patch ProfilePatch) check() error {
	if patch.TeachingNotesAppend != nil && patch.TeachingNotesReplace != nil {
		return bad("teaching_notes_append", "send either teaching_notes_append or teaching_notes_replace, not both")
	}
	if patch.Level != nil && !slices.Contains(levels, *patch.Level) {
		return bad("level", "must be "+strings.Join(levels, ", "))
	}
	if patch.GoalDeadline != nil && *patch.GoalDeadline != "" {
		if _, err := domain.ParseDate(*patch.GoalDeadline); err != nil {
			return bad("goal_deadline", "must look like 2027-03-01")
		}
	}
	if patch.Timezone != nil {
		if _, err := domain.Location(*patch.Timezone); err != nil {
			return bad("timezone", "must be an IANA name such as Asia/Kolkata")
		}
	}
	if c := patch.ReviewCapText; c != nil && (*c < 0 || *c > MaxCapText) {
		return bad("review_cap_text", fmt.Sprintf("must be 0 to %d", MaxCapText))
	}
	if c := patch.ReviewCapVoice; c != nil && (*c < 0 || *c > MaxCapVoice) {
		return bad("review_cap_voice", fmt.Sprintf("must be 0 to %d", MaxCapVoice))
	}
	return firstErr(textField("name", patch.Name, 1, 80), textField("goal", patch.Goal, 0, 120),
		textField("teaching_notes_append", patch.TeachingNotesAppend, 1, MaxNoteAppend),
		textField("teaching_notes_replace", patch.TeachingNotesReplace, 0, MaxTeachingNotes),
		listField("interests_add", patch.InterestsAdd, maxInterest), listField("interests_remove", patch.InterestsRemove, maxInterest),
		listField("transcription_quirks_add", patch.QuirksAdd, maxQuirk), listField("transcription_quirks_remove", patch.QuirksRemove, maxQuirk))
}

func firstErr(errs ...error) error {
	for _, e := range errs {
		if e != nil {
			return e
		}
	}
	return nil
}

// applyProfile updates the profile inside the caller's transaction, which locked the user.
func (l *Lessons) applyProfile(ctx context.Context, tx store.Tx, user store.User, patch ProfilePatch) (store.User, store.Profile, error) {
	if err := patch.check(); err != nil {
		return user, store.Profile{}, err
	}
	p, err := tx.Profile(ctx, user.ID)
	if err != nil {
		return user, store.Profile{}, err
	}
	now := l.Clock.Now()
	if patch.Name != nil || patch.Timezone != nil {
		if patch.Name != nil {
			user.DisplayName = strings.TrimSpace(*patch.Name)
		}
		if patch.Timezone != nil {
			user.Timezone = *patch.Timezone
		}
		if err := tx.UpdateUser(ctx, user); err != nil {
			return user, store.Profile{}, err
		}
	}
	loc, err := domain.Location(user.Timezone)
	if err != nil {
		return user, store.Profile{}, err
	}
	if patch.Level != nil {
		p.Level = *patch.Level
	}
	if patch.Goal != nil {
		p.Goal = strings.TrimSpace(*patch.Goal)
	}
	if patch.GoalDeadline != nil {
		p.GoalDeadline = domain.Date{}
		if *patch.GoalDeadline != "" {
			p.GoalDeadline, _ = domain.ParseDate(*patch.GoalDeadline) // checked above
		}
	}
	if patch.Romaji != nil {
		p.Romaji = *patch.Romaji
	}
	if patch.TeachingNotesReplace != nil {
		p.TeachingNotes = strings.TrimSpace(*patch.TeachingNotesReplace)
	}
	if patch.TeachingNotesAppend != nil {
		note := fmt.Sprintf("- %s: %s", domain.LocalDate(now, loc), strings.TrimSpace(*patch.TeachingNotesAppend))
		notes := note
		if p.TeachingNotes != "" {
			notes = p.TeachingNotes + "\n" + note
		}
		if utf8.RuneCountInString(notes) > MaxTeachingNotes {
			return user, store.Profile{}, bad("teaching_notes_append", fmt.Sprintf(
				"the notes would pass %d characters; send teaching_notes_replace with all notes rewritten concisely", MaxTeachingNotes))
		}
		p.TeachingNotes = notes
	}
	for _, s := range patch.InterestsAdd {
		if s = strings.TrimSpace(s); !slices.Contains(p.Interests, s) {
			p.Interests = append(p.Interests, s)
		}
	}
	for _, s := range patch.InterestsRemove {
		p.Interests = slices.DeleteFunc(p.Interests, func(x string) bool { return x == strings.TrimSpace(s) })
	}
	for _, s := range patch.QuirksRemove {
		p.Quirks = slices.DeleteFunc(p.Quirks, func(x string) bool { return x == strings.TrimSpace(s) })
	}
	for _, s := range patch.QuirksAdd {
		if s = strings.TrimSpace(s); !slices.Contains(p.Quirks, s) {
			p.Quirks = append(p.Quirks, s)
		}
	}
	if len(p.Interests) > maxListItems {
		return user, store.Profile{}, bad("interests_add", fmt.Sprintf("a learner keeps at most %d interests; remove some with interests_remove first", maxListItems))
	}
	if len(p.Quirks) > maxListItems {
		return user, store.Profile{}, bad("transcription_quirks_add", fmt.Sprintf("a learner keeps at most %d quirks; remove some with transcription_quirks_remove first", maxListItems))
	}
	if patch.ReviewCapText != nil {
		p.ReviewCapText = *patch.ReviewCapText
	}
	if patch.ReviewCapVoice != nil {
		p.ReviewCapVoice = *patch.ReviewCapVoice
	}
	if p.OnboardedAt.IsZero() && !onboardingNeeded(p) {
		p.OnboardedAt = now
	}
	return user, p, tx.SaveProfile(ctx, p, now)
}
