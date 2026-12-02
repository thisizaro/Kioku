// Package app holds Kioku's use cases. It depends on store interfaces, never on a driver, and
// is shared by the MCP tools and, later, the dashboard.
package app

import (
	"context"
	"errors"
	"fmt"
	"math"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
)

// Lesson session timing (ARCHITECTURE 9.4, DEC-0027).
const (
	resumeWindow  = 90 * time.Minute // start_session resumes a session this recent
	idleLimit     = 3 * time.Hour    // an open session idle longer is closed automatically
	retryWindow   = 10 * time.Minute // end_session without an id reaches a lesson closed this recently
	maxAutoMinute = 120              // minutes are capped unless Claude gives them
)

// Limits shared with the MCP tools, which check them before calling the app.
const (
	MaxMinutes = 240 // the most minutes Claude may report for a lesson
	MaxReviews = 30  // the most due words start_session may return
)

// Purpose says what a tool call needs a session for.
type Purpose int

const (
	// ForWrite is any call that saves lesson data.
	ForWrite Purpose = iota
	// ForEnd is end_session, which may reach a lesson it closed moments ago.
	ForEnd
)

var errNoSession = &domain.KiokuError{Field: "session_id", Message: "no such session; omit it, or use the one start_session returned"}

// Sessions manages lesson sessions.
type Sessions struct {
	DB    store.DB
	Clock clock.Clock
}

// Started is the result of Start.
type Started struct {
	Session store.Session
	Resumed bool
}

// Start opens a lesson, or resumes one with activity in the last 90 minutes. It first closes
// lessons left idle for more than 3 hours.
func (s *Sessions) Start(ctx context.Context, userID uuid.UUID, mode string) (Started, error) {
	mode, err := checkMode(mode)
	if err != nil {
		return Started{}, err
	}
	var out Started
	err = s.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return err
		}
		now := s.Clock.Now()
		if err := s.autoClose(ctx, tx, user.ID, now); err != nil {
			return err
		}
		open, err := tx.LatestSession(ctx, user.ID, store.SessionOpen)
		if err == nil && now.Sub(open.LastActivityAt) <= resumeWindow {
			if open.Mode != mode && open.Mode != "mixed" {
				open.Mode = "mixed"
				if err := tx.SetSessionMode(ctx, open.ID, open.Mode); err != nil {
					return err
				}
			}
			open.LastActivityAt = now
			out = Started{Session: open, Resumed: true}
			return tx.TouchSession(ctx, open.ID, now)
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
		if err == nil { // open but older than the resume window: it ends where it stopped
			if err := endAt(ctx, tx, open, store.SessionAutoClosed); err != nil {
				return err
			}
		}
		out.Session, err = s.create(ctx, tx, user, now, mode)
		return err
	})
	if err != nil {
		return Started{}, fmt.Errorf("start session: %w", err)
	}
	return out, nil
}

// Resolve finds the session a tool call belongs to, inside the caller's transaction, which
// must have locked the user. With an id, it must be the user's own; a closed session is
// accepted for late writes. Without one, it is the open session active in the last 3 hours,
// for end_session the lesson closed in the last 10 minutes, and otherwise a new one.
func (s *Sessions) Resolve(ctx context.Context, tx store.Tx, user store.User, id string, p Purpose) (store.Session, error) {
	now := s.Clock.Now()
	// A stale lesson ends at its last activity first, so a late id cannot bring it back.
	if err := s.autoClose(ctx, tx, user.ID, now); err != nil {
		return store.Session{}, err
	}
	if id != "" {
		sid, err := uuid.Parse(id)
		if err != nil {
			return store.Session{}, errNoSession
		}
		found, err := tx.Session(ctx, user.ID, sid)
		if errors.Is(err, store.ErrNotFound) {
			return store.Session{}, errNoSession
		}
		if err != nil {
			return store.Session{}, err
		}
		if found.Status == store.SessionOpen {
			found.LastActivityAt = now
			return found, tx.TouchSession(ctx, found.ID, now)
		}
		return found, nil
	}
	if open, err := tx.LatestSession(ctx, user.ID, store.SessionOpen); err == nil {
		open.LastActivityAt = now
		return open, tx.TouchSession(ctx, open.ID, now)
	} else if !errors.Is(err, store.ErrNotFound) {
		return store.Session{}, err
	}
	if p == ForEnd {
		closed, err := tx.LatestClosedSession(ctx, user.ID)
		if err == nil && now.Sub(closed.EndedAt) <= retryWindow {
			return closed, nil
		}
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return store.Session{}, err
		}
	}
	return s.create(ctx, tx, user, now, "text")
}

// End closes a lesson: the given session, or the one Resolve finds. A lesson already closed,
// or closed automatically, keeps its end time and minutes unless minutes are given.
func (s *Sessions) End(ctx context.Context, userID uuid.UUID, id string, minutes *int) (store.Session, error) {
	if minutes != nil && (*minutes < 1 || *minutes > MaxMinutes) {
		return store.Session{}, &domain.KiokuError{Field: "minutes", Message: fmt.Sprintf("must be 1 to %d", MaxMinutes)}
	}
	var out store.Session
	err := s.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return err
		}
		found, err := s.Resolve(ctx, tx, user, id, ForEnd)
		if err != nil {
			return err
		}
		out, err = s.Close(ctx, tx, found, minutes)
		return err
	})
	if err != nil {
		return store.Session{}, fmt.Errorf("end session: %w", err)
	}
	return out, nil
}

// Close marks a session closed inside the caller's transaction.
func (s *Sessions) Close(ctx context.Context, tx store.Tx, ses store.Session, minutes *int) (store.Session, error) {
	if ses.Status == store.SessionOpen {
		ses.EndedAt = s.Clock.Now()
		ses.Minutes = lessonMinutes(ses.StartedAt, ses.EndedAt)
	}
	if minutes != nil {
		ses.Minutes = *minutes
	}
	ses.Status = store.SessionClosed
	return ses, tx.EndSession(ctx, ses.ID, ses.Status, ses.EndedAt, ses.Minutes)
}

// Streak returns the learner's streak as of now in their time zone.
func (s *Sessions) Streak(ctx context.Context, userID uuid.UUID) (domain.Streak, error) {
	var out domain.Streak
	err := s.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		user, err := tx.LockUser(ctx, userID)
		if err != nil {
			return err
		}
		loc, err := domain.Location(user.Timezone)
		if err != nil {
			return fmt.Errorf("user time zone: %w", err)
		}
		days, err := tx.PracticeDays(ctx, user.ID)
		if err != nil {
			return err
		}
		out = domain.StreakOf(days, domain.LocalDate(s.Clock.Now(), loc))
		return nil
	})
	if err != nil {
		return domain.Streak{}, fmt.Errorf("streak: %w", err)
	}
	return out, nil
}

// autoClose closes the user's sessions idle for more than 3 hours, as of their last activity.
func (s *Sessions) autoClose(ctx context.Context, tx store.Tx, userID uuid.UUID, now time.Time) error {
	idle, err := tx.OpenSessionsIdleSince(ctx, userID, now.Add(-idleLimit))
	if err != nil {
		return err
	}
	for _, ses := range idle {
		if err := endAt(ctx, tx, ses, store.SessionAutoClosed); err != nil {
			return err
		}
	}
	return nil
}

// endAt ends a session at its last activity.
func endAt(ctx context.Context, tx store.Tx, ses store.Session, status string) error {
	return tx.EndSession(ctx, ses.ID, status, ses.LastActivityAt, lessonMinutes(ses.StartedAt, ses.LastActivityAt))
}

func (s *Sessions) create(ctx context.Context, tx store.Tx, user store.User, now time.Time, mode string) (store.Session, error) {
	loc, err := domain.Location(user.Timezone)
	if err != nil {
		return store.Session{}, fmt.Errorf("user time zone: %w", err)
	}
	unit, err := currentUnitID(ctx, tx, user.ID)
	if err != nil {
		return store.Session{}, err
	}
	ses := store.Session{
		ID: uuid.New(), UserID: user.ID, Status: store.SessionOpen, Mode: mode,
		StartedAt: now, LastActivityAt: now, LocalDate: domain.LocalDate(now, loc), PlanUnitID: unit,
	}
	return ses, tx.CreateSession(ctx, ses)
}

// lessonMinutes rounds up to whole minutes and caps at 120.
func lessonMinutes(start, end time.Time) int {
	return min(maxAutoMinute, max(0, int(math.Ceil(end.Sub(start).Minutes()))))
}

func checkMode(mode string) (string, error) {
	switch mode {
	case "":
		return "text", nil
	case "text", "voice", "mixed":
		return mode, nil
	}
	return "", &domain.KiokuError{Field: "mode", Message: "must be text, voice or mixed"}
}
