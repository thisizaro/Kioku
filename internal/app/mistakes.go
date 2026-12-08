package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/japanese"
	"github.com/thisizaro/kioku/internal/store"
)

// MistakeInput is one observation of a recurring error, or a correct use of one.
type MistakeInput struct {
	PatternKey, Category, Kind string // Kind: error (default) or correct_use
	Description, Wrong, Right  string
}

// MistakeResult is the pattern after one observation. Problem explains an item that was not
// saved; the other items are saved anyway (ARCHITECTURE 9.5).
type MistakeResult struct {
	PatternKey string
	Status     string
	Errors     int
	Streak     int
	Changed    string // new, updated, fixed, relapsed, ignored or invalid
	Problem    string
}

// Logged is the result of LogMistakes.
type Logged struct {
	SessionID uuid.UUID
	Results   []MistakeResult
}

// FocusMistake is a pattern to work on in this lesson.
type FocusMistake struct {
	Key, Category, Description, ExampleWrong, ExampleRight, Status string
	Errors                                                         int
}

const (
	focusLimit   = 3
	patternLimit = 20
)

// LogMistakes records observations of recurring errors in the current lesson.
func (l *Lessons) LogMistakes(ctx context.Context, userID uuid.UUID, sessionID string, items []MistakeInput) (Logged, error) {
	var out Logged
	err := l.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return err
		}
		ses, err := l.Sessions.Resolve(ctx, tx, user, sessionID, ForWrite)
		if err != nil {
			return err
		}
		out.SessionID = ses.ID
		out.Results, err = l.logIn(ctx, tx, user, ses, items)
		return err
	})
	if err != nil {
		return Logged{}, fmt.Errorf("log mistakes: %w", err)
	}
	return out, nil
}

func (l *Lessons) logIn(ctx context.Context, tx store.Tx, user store.User, ses store.Session, items []MistakeInput) ([]MistakeResult, error) {
	now := l.Clock.Now()
	loc, err := domain.Location(user.Timezone)
	if err != nil {
		return nil, fmt.Errorf("time zone: %w", err)
	}
	out := make([]MistakeResult, 0, len(items))
	for i, in := range items {
		if store.HasNUL(in.PatternKey, in.Category, in.Description, in.Wrong, in.Right) {
			return nil, &domain.KiokuError{Field: fmt.Sprintf("mistakes[%d]", i), Message: "contains a NUL character"}
		}
		kind := in.Kind
		if kind == "" {
			kind = "error"
		}
		p, err := tx.MistakePattern(ctx, user.ID, in.PatternKey)
		exists := err == nil
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return nil, err
		}
		if !exists && kind == "error" && in.Description == "" {
			out = append(out, MistakeResult{PatternKey: in.PatternKey, Changed: "invalid",
				Problem: "description is required the first time a pattern is logged"})
			continue
		}
		state := domain.Mistake{Status: p.Status, Errors: p.Errors, Streak: p.Streak, Relapses: p.Relapses,
			LastCorrect: p.LastCorrectAt}
		if p.LastCorrectSessionID != uuid.Nil {
			state.LastSession = p.LastCorrectSessionID.String()
		}
		if kind == "error" && exists && in.Wrong != "" {
			dup, err := alreadyLogged(ctx, tx, ses.ID, p.ID, in.Wrong)
			if err != nil {
				return nil, err
			}
			if dup {
				out = append(out, MistakeResult{PatternKey: p.Key, Status: p.Status, Errors: p.Errors, Streak: p.Streak,
					Changed: "ignored", Problem: "already saved in this lesson"})
				continue
			}
		}
		changed := state.Apply(kind, exists, now, loc, ses.ID.String())
		if changed == "ignored" {
			out = append(out, MistakeResult{PatternKey: in.PatternKey, Changed: changed})
			continue
		}
		if !exists {
			p = store.MistakePattern{ID: uuid.New(), UserID: user.ID, Key: in.PatternKey, FirstSeenAt: now}
		}
		p.Category = in.Category
		if in.Description != "" {
			p.Description = in.Description
		}
		if kind == "error" { // the examples follow the latest error
			if in.Wrong != "" {
				p.ExampleWrong = in.Wrong
			}
			if in.Right != "" {
				p.ExampleRight = in.Right
			}
		}
		p.Status, p.Errors, p.Streak, p.Relapses, p.LastSeenAt = state.Status, state.Errors, state.Streak, state.Relapses, now
		p.LastCorrectAt, p.LastCorrectSessionID = state.LastCorrect, uuid.Nil
		if state.LastSession != "" {
			if p.LastCorrectSessionID, err = uuid.Parse(state.LastSession); err != nil {
				return nil, fmt.Errorf("last correct session: %w", err)
			}
		}
		if err := tx.SaveMistakePattern(ctx, p); err != nil {
			return nil, err
		}
		if err := tx.CreateMistakeEvent(ctx, store.MistakeEvent{ID: uuid.New(), PatternID: p.ID, SessionID: ses.ID,
			Kind: kind, Wrong: in.Wrong, Right: in.Right, CreatedAt: now}); err != nil {
			return nil, err
		}
		out = append(out, MistakeResult{PatternKey: p.Key, Status: p.Status, Errors: p.Errors, Streak: p.Streak, Changed: changed})
	}
	return out, nil
}

// alreadyLogged reports whether this lesson already recorded the same wrong sentence for the
// pattern. Claude may log an error mid-lesson and send it again in end_session; only an
// instruction stopped that from counting twice. Spacing, case and edge punctuation do not make
// a sentence new (japanese.NormalizeSurface).
func alreadyLogged(ctx context.Context, tx store.Tx, sessionID, patternID uuid.UUID, wrong string) (bool, error) {
	seen, err := tx.SessionErrorWrongs(ctx, sessionID, patternID)
	if err != nil {
		return false, err
	}
	want := japanese.NormalizeSurface(wrong)
	for _, s := range seen {
		if japanese.NormalizeSurface(s) == want {
			return true, nil
		}
	}
	return false, nil
}

// focus reads the patterns to work on and the keys Claude should reuse.
func focus(ctx context.Context, tx store.Tx, userID uuid.UUID) ([]FocusMistake, []string, error) {
	pats, err := tx.FocusMistakes(ctx, userID, focusLimit)
	if err != nil {
		return nil, nil, err
	}
	out := []FocusMistake{}
	for _, p := range pats {
		out = append(out, FocusMistake{Key: p.Key, Category: p.Category, Description: p.Description,
			ExampleWrong: p.ExampleWrong, ExampleRight: p.ExampleRight, Status: p.Status, Errors: p.Errors})
	}
	keys, err := tx.PatternKeys(ctx, userID, patternLimit)
	return out, keys, err
}

// alreadySaved reports each item's pattern as it is, without applying it again, for a retried
// end_session.
func alreadySaved(ctx context.Context, tx store.Tx, userID uuid.UUID, items []MistakeInput) ([]MistakeResult, error) {
	out := make([]MistakeResult, 0, len(items))
	for i, in := range items {
		if store.HasNUL(in.PatternKey, in.Category, in.Description, in.Wrong, in.Right) {
			return nil, &domain.KiokuError{Field: fmt.Sprintf("mistakes[%d]", i), Message: "contains a NUL character"}
		}
		r := MistakeResult{PatternKey: in.PatternKey, Changed: "ignored", Problem: "already saved by the first end_session of this lesson"}
		p, err := tx.MistakePattern(ctx, userID, in.PatternKey)
		switch {
		case err == nil:
			r.Status, r.Errors, r.Streak = p.Status, p.Errors, p.Streak
		case !errors.Is(err, store.ErrNotFound):
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}
