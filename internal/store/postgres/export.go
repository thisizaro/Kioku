package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
)

// The export queries read every row of one user in a stable order. All are parameterised
// and scoped by user_id; mistake events have no user_id and are scoped through their pattern.

// Both transaction types export (AsExporter relies on it at run time).
var _ store.Exporter = tx{}

func (t tx) AllUsers(ctx context.Context) ([]store.User, error) {
	rows, err := t.Query(ctx, `SELECT id, display_name, timezone, created_at FROM users ORDER BY created_at, id`)
	if err != nil {
		return nil, wrap("all users", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.User, error) {
		var u store.User
		err := r.Scan(&u.ID, &u.DisplayName, &u.Timezone, &u.CreatedAt)
		u.CreatedAt = u.CreatedAt.UTC()
		return u, err
	})
	return out, wrap("all users", err)
}

func (t tx) ExportUser(ctx context.Context, id uuid.UUID) (store.User, error) {
	u := store.User{ID: id}
	err := t.QueryRow(ctx, `SELECT display_name, timezone, created_at FROM users WHERE id = $1`, id).
		Scan(&u.DisplayName, &u.Timezone, &u.CreatedAt)
	if err != nil {
		return store.User{}, wrap("export user", err)
	}
	u.CreatedAt = u.CreatedAt.UTC()
	return u, nil
}

func (t tx) ExportSessions(ctx context.Context, userID uuid.UUID) ([]store.SessionRow, error) {
	rows, err := t.Query(ctx, `SELECT `+sessionColumns+`, coalesce(summary, ''), coalesce(next_plan, ''), good_sentences::text,
			longest_jp_stretch_min::float8, english_switches
		FROM sessions WHERE user_id = $1 ORDER BY started_at, id`, userID)
	if err != nil {
		return nil, wrap("export sessions", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.SessionRow, error) {
		var row store.SessionRow
		s, n := &row.Session, &row.Notes
		var ended *time.Time
		var day, good string
		var stretch *float64
		var switches *int
		if err := r.Scan(&s.ID, &s.UserID, &s.Status, &s.Mode, &s.StartedAt, &s.LastActivityAt, &ended, &day, &s.Minutes,
			&n.Summary, &n.NextPlan, &good, &stretch, &switches); err != nil {
			return row, err
		}
		d, err := domain.ParseDate(day)
		if err != nil {
			return row, fmt.Errorf("session date: %w", err)
		}
		s.LocalDate, s.StartedAt, s.LastActivityAt, s.EndedAt = d, s.StartedAt.UTC(), s.LastActivityAt.UTC(), fromNull(ended)
		n.EnglishSwitches = -1
		if switches != nil {
			n.EnglishSwitches = *switches
		}
		if stretch != nil {
			n.LongestJPStretchMin = *stretch
		}
		return row, json.Unmarshal([]byte(good), &n.GoodSentences)
	})
	return out, wrap("export sessions", err)
}

func (t tx) ExportWords(ctx context.Context, userID uuid.UUID) ([]store.Word, error) {
	rows, err := t.Query(ctx, `SELECT `+wordColumns+`, w.plan_unit_id FROM words w
		WHERE w.user_id = $1 ORDER BY w.created_at, w.id`, userID)
	if err != nil {
		return nil, wrap("export words", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.Word, error) {
		var unit *uuid.UUID
		w, err := scanWord(r, &unit)
		if unit != nil {
			w.PlanUnitID = *unit
		}
		return w, err
	})
	return out, wrap("export words", err)
}

func (t tx) ExportCards(ctx context.Context, userID uuid.UUID) ([]store.ExportCard, error) {
	rows, err := t.Query(ctx, `SELECT `+cardColumns+`, c.suspended FROM cards c WHERE c.user_id = $1 ORDER BY c.id`, userID)
	if err != nil {
		return nil, wrap("export cards", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.ExportCard, error) {
		var c store.ExportCard
		var last *time.Time
		if err := r.Scan(append(cardDest(&c.Card, &last), &c.Suspended)...); err != nil {
			return c, err
		}
		c.Card.Due, c.Card.LastReview = c.Card.Due.UTC(), fromNull(last)
		return c, nil
	})
	return out, wrap("export cards", err)
}

func (t tx) ExportReviewLogs(ctx context.Context, userID uuid.UUID) ([]store.ReviewLog, error) {
	rows, err := t.Query(ctx, `SELECT id, user_id, card_id, session_id, result, mode, rating, coalesce(note, ''), coalesce(answer, ''), reviewed_at,
			state, due, stability, difficulty, scheduled_days, remaining_steps
		FROM review_logs WHERE user_id = $1 ORDER BY reviewed_at, id`, userID)
	if err != nil {
		return nil, wrap("export review logs", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.ReviewLog, error) {
		var l store.ReviewLog
		var session *uuid.UUID
		if err := r.Scan(&l.ID, &l.UserID, &l.CardID, &session, &l.Result, &l.Mode, &l.Rating, &l.Note, &l.Answer, &l.ReviewedAt,
			&l.State, &l.Due, &l.Stability, &l.Difficulty, &l.ScheduledDays, &l.RemainingSteps); err != nil {
			return l, err
		}
		if session != nil {
			l.SessionID = *session
		}
		l.ReviewedAt, l.Due = l.ReviewedAt.UTC(), l.Due.UTC()
		return l, nil
	})
	return out, wrap("export review logs", err)
}

func (t tx) ExportMistakePatterns(ctx context.Context, userID uuid.UUID) ([]store.MistakePattern, error) {
	rows, err := t.Query(ctx, `SELECT `+mistakeColumns+` FROM mistake_patterns WHERE user_id = $1
		ORDER BY first_seen_at, id`, userID)
	if err != nil {
		return nil, wrap("export mistakes", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.MistakePattern, error) { return scanMistake(r) })
	return out, wrap("export mistakes", err)
}

func (t tx) ExportMistakeEvents(ctx context.Context, userID uuid.UUID) ([]store.MistakeEvent, error) {
	rows, err := t.Query(ctx, `SELECT e.id, e.pattern_id, e.session_id, e.kind, coalesce(e.wrong, ''), coalesce(e."right", ''), e.created_at
		FROM mistake_events e JOIN mistake_patterns p ON p.id = e.pattern_id
		WHERE p.user_id = $1 ORDER BY e.created_at, e.id`, userID)
	if err != nil {
		return nil, wrap("export mistake events", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.MistakeEvent, error) {
		var e store.MistakeEvent
		var session *uuid.UUID
		if err := r.Scan(&e.ID, &e.PatternID, &session, &e.Kind, &e.Wrong, &e.Right, &e.CreatedAt); err != nil {
			return e, err
		}
		if session != nil {
			e.SessionID = *session
		}
		e.CreatedAt = e.CreatedAt.UTC()
		return e, nil
	})
	return out, wrap("export mistake events", err)
}

func (t tx) ExportPlans(ctx context.Context, userID uuid.UUID) ([]store.ExportPlan, error) {
	rows, err := t.Query(ctx, `SELECT id, title, goal, start_date::text, status, created_at FROM course_plans
		WHERE user_id = $1 ORDER BY created_at, id`, userID)
	if err != nil {
		return nil, wrap("export plans", err)
	}
	out, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.ExportPlan, error) {
		p := store.ExportPlan{Plan: store.Plan{UserID: userID}}
		var start string
		if err := r.Scan(&p.Plan.ID, &p.Plan.Title, &p.Plan.Goal, &start, &p.Plan.Status, &p.Plan.CreatedAt); err != nil {
			return p, err
		}
		d, err := domain.ParseDate(start)
		if err != nil {
			return p, fmt.Errorf("plan start: %w", err)
		}
		p.Plan.StartDate, p.Plan.CreatedAt = d, p.Plan.CreatedAt.UTC()
		return p, nil
	})
	if err != nil {
		return nil, wrap("export plans", err)
	}
	// One query for every unit, joined to the plan so another user's units can never match.
	rows, err = t.Query(ctx, `SELECT u.id, u.plan_id, u.week, u.situation, u.grammar_points::text, u.target_words, u.can_do,
			u.checkpoint, u.status, u.completed_at
		FROM plan_units u JOIN course_plans p ON p.id = u.plan_id
		WHERE p.user_id = $1 ORDER BY u.plan_id, u.week`, userID)
	if err != nil {
		return nil, wrap("export units", err)
	}
	units, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (store.Unit, error) {
		var u store.Unit
		var grammar string
		var done *time.Time
		if err := r.Scan(&u.ID, &u.PlanID, &u.Week, &u.Situation, &grammar, &u.TargetWords, &u.CanDo, &u.Checkpoint, &u.Status, &done); err != nil {
			return u, err
		}
		u.CompletedAt = fromNull(done)
		return u, json.Unmarshal([]byte(grammar), &u.GrammarPoints)
	})
	if err != nil {
		return nil, wrap("export units", err)
	}
	index := make(map[uuid.UUID]int, len(out))
	for i, p := range out {
		index[p.Plan.ID] = i
	}
	for _, u := range units {
		i := index[u.PlanID]
		out[i].Units = append(out[i].Units, u)
	}
	return out, nil
}
