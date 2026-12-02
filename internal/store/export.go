package store

import (
	"context"
	"errors"

	"github.com/google/uuid"
)

// ExportCard is a card with the columns that Card leaves out.
type ExportCard struct {
	Card      Card
	Suspended bool
}

// ExportPlan is a course plan, active or archived, with its units by week.
type ExportPlan struct {
	Plan  Plan
	Units []Unit
}

// Exporter reads everything about a learner, for `kioku export` and `kioku report`. It is
// kept apart from Tx because only the maintenance commands need it; a Tx from either store
// also implements it (see AsExporter). Every method scopes its rows by user, and each list
// has a stable order so two exports of the same data are identical.
type Exporter interface {
	// AllUsers lists every user, oldest first.
	AllUsers(ctx context.Context) ([]User, error)
	// ExportUser reads one user without locking it; ErrNotFound if there is none.
	ExportUser(ctx context.Context, id uuid.UUID) (User, error)
	// ExportSessions lists every session in any status with its notes, by start time.
	ExportSessions(ctx context.Context, userID uuid.UUID) ([]SessionRow, error)
	// ExportWords lists every word with the unit it was added in, by creation time.
	ExportWords(ctx context.Context, userID uuid.UUID) ([]Word, error)
	// ExportCards lists every card, by id.
	ExportCards(ctx context.Context, userID uuid.UUID) ([]ExportCard, error)
	// ExportReviewLogs lists every graded review, by review time.
	ExportReviewLogs(ctx context.Context, userID uuid.UUID) ([]ReviewLog, error)
	// ExportMistakePatterns lists every pattern in any status, by first sighting.
	ExportMistakePatterns(ctx context.Context, userID uuid.UUID) ([]MistakePattern, error)
	// ExportMistakeEvents lists every event of the user's patterns, by time.
	ExportMistakeEvents(ctx context.Context, userID uuid.UUID) ([]MistakeEvent, error)
	// ExportPlans lists every plan with its units, by creation time.
	ExportPlans(ctx context.Context, userID uuid.UUID) ([]ExportPlan, error)
}

// ErrNoExporter means the transaction's store cannot export.
var ErrNoExporter = errors.New("this store cannot export")

// AsExporter returns the Exporter side of a transaction.
func AsExporter(tx Tx) (Exporter, error) {
	if e, ok := tx.(Exporter); ok {
		return e, nil
	}
	return nil, ErrNoExporter
}
