package app

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
)

// EndInput is everything Claude sends when a lesson ends.
type EndInput struct {
	SessionID           string
	Summary             string
	Minutes             *int
	Mode                string
	NewWords            []WordInput
	Reviews             []ReviewInput
	Mistakes            []MistakeInput
	Profile             *ProfilePatch
	NextPlan            string
	GoodSentences       []string
	LongestJPStretchMin *float64
	EnglishSwitches     *int
	UnitCompleted       bool // the learner passed the current unit's checkpoint
}

// Saved counts what end_session stored.
type Saved struct {
	WordsAdded, WordsKnown, Reviews, Duplicates, Mistakes int
}

// Ended is the result of End.
type Ended struct {
	SessionID   uuid.UUID
	Saved       Saved
	Unknown     []string
	Mistakes    []MistakeResult
	Minutes     int
	LocalDate   domain.Date
	Streak      domain.Streak
	DueTomorrow int          // due by the end of tomorrow, overdue included
	Course      *CourseEnded // nil unless UnitCompleted
}

// End saves a whole lesson in one transaction: words, reviews, notes, then the session is
// closed. Calling it again for the same lesson saves nothing twice and updates the notes.
func (l *Lessons) End(ctx context.Context, userID uuid.UUID, in EndInput) (Ended, error) {
	if store.HasNUL(append([]string{in.Summary, in.NextPlan}, in.GoodSentences...)...) {
		return Ended{}, &domain.KiokuError{Field: "summary", Message: "the lesson notes contain a NUL character"}
	}
	if strings.TrimSpace(in.Summary) == "" {
		return Ended{}, &domain.KiokuError{Field: "summary", Message: "is required: 2 to 4 sentences about the lesson"}
	}
	if in.Minutes != nil && (*in.Minutes < 1 || *in.Minutes > MaxMinutes) {
		return Ended{}, &domain.KiokuError{Field: "minutes", Message: fmt.Sprintf("must be 1 to %d", MaxMinutes)}
	}
	if in.Mode != "" {
		if _, err := checkMode(in.Mode); err != nil {
			return Ended{}, err
		}
	}
	var out Ended
	err := l.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return err
		}
		loc, err := domain.Location(user.Timezone)
		if err != nil {
			return fmt.Errorf("user time zone: %w", err)
		}
		ses, err := l.Sessions.Resolve(ctx, tx, user, in.SessionID, ForEnd)
		if err != nil {
			return err
		}
		// A lesson closed by end_session means this is a retry of an end_session that
		// succeeded: mistakes and the note append were saved then and are not applied again.
		// An auto-closed lesson was never saved by end_session, so it is not a retry.
		retry := ses.Status == store.SessionClosed
		added, err := l.Words.AddIn(ctx, tx, user, ses, in.NewWords)
		if err != nil {
			return err
		}
		rec, err := l.Reviews.RecordIn(ctx, tx, user, ses, in.Reviews)
		if err != nil {
			return err
		}
		var mistakes []MistakeResult
		if retry {
			mistakes, err = alreadySaved(ctx, tx, user.ID, in.Mistakes)
		} else {
			mistakes, err = l.logIn(ctx, tx, user, ses, in.Mistakes)
		}
		if err != nil {
			return err
		}
		logged := 0
		for _, m := range mistakes {
			if m.Problem == "" && m.Changed != "ignored" {
				logged++
			}
		}
		if in.Profile != nil {
			patch := *in.Profile
			if retry {
				patch.TeachingNotesAppend = nil
			}
			if _, _, err := l.applyProfile(ctx, tx, user, patch); err != nil {
				return err
			}
		}
		var course *CourseEnded
		if in.UnitCompleted {
			if course, err = l.completeUnit(ctx, tx, user.ID, ses); err != nil {
				return err
			}
		}
		if in.Mode != "" && in.Mode != ses.Mode {
			if err := tx.SetSessionMode(ctx, ses.ID, in.Mode); err != nil {
				return err
			}
		}
		notes := store.SessionNotes{Summary: strings.TrimSpace(in.Summary), NextPlan: strings.TrimSpace(in.NextPlan),
			GoodSentences: in.GoodSentences, EnglishSwitches: -1}
		if in.LongestJPStretchMin != nil {
			notes.LongestJPStretchMin = *in.LongestJPStretchMin
		}
		if in.EnglishSwitches != nil {
			notes.EnglishSwitches = *in.EnglishSwitches
		}
		if err := tx.SetSessionNotes(ctx, ses.ID, notes); err != nil {
			return err
		}
		closed, err := l.Sessions.Close(ctx, tx, ses, in.Minutes)
		if err != nil {
			return err
		}
		days, err := tx.PracticeDays(ctx, user.ID)
		if err != nil {
			return err
		}
		today := domain.LocalDate(l.Clock.Now(), loc)
		_, due, err := tx.DueCards(ctx, user.ID, today.AddDays(2).Start(loc), 0)
		if err != nil {
			return err
		}
		out = Ended{
			SessionID: ses.ID, Unknown: rec.Unknown, Mistakes: mistakes, Minutes: closed.Minutes, LocalDate: closed.LocalDate,
			Saved: Saved{WordsAdded: len(added.New), WordsKnown: len(added.Known), Reviews: len(rec.Done),
				Duplicates: len(rec.Duplicates), Mistakes: logged},
			Streak: domain.StreakOf(days, today), DueTomorrow: due, Course: course,
		}
		return nil
	})
	if err != nil {
		return Ended{}, fmt.Errorf("end session: %w", err)
	}
	return out, nil
}
