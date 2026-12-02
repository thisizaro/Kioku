// Package store defines how Kioku reads and writes its data. Business logic depends on these
// interfaces; only store/postgres knows the database driver.
package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/domain"
)

var (
	// ErrNotFound means the row does not exist or belongs to another user.
	ErrNotFound = errors.New("not found")
	// ErrDuplicate means a unique key is already taken.
	ErrDuplicate = errors.New("duplicate")
)

// User is a learner.
type User struct {
	ID          uuid.UUID
	DisplayName string
	Timezone    string // IANA name
	CreatedAt   time.Time
}

// Token is an access token. Only its HMAC hash is stored.
type Token struct {
	ID         uuid.UUID
	UserID     uuid.UUID
	Label      string // "claude-connector" or "dashboard"
	Hash       string // hex HMAC-SHA256 of the token
	CreatedAt  time.Time
	LastUsedAt time.Time // zero if never used
	RevokedAt  time.Time // zero if valid
}

// Session statuses.
const (
	SessionOpen       = "open"
	SessionClosed     = "closed"
	SessionAutoClosed = "auto_closed"
)

// Thresholds for a practice day (ARCHITECTURE 9.6): any one of them is enough.
const (
	PracticeMinutes = 5
	PracticeReviews = 3
	PracticeWords   = 1
)

// Session is one lesson. LocalDate is the learner's day when it started.
type Session struct {
	ID             uuid.UUID
	UserID         uuid.UUID
	Status         string
	Mode           string // text, voice or mixed
	StartedAt      time.Time
	LastActivityAt time.Time
	EndedAt        time.Time // zero while open
	LocalDate      domain.Date
	Minutes        int // 0 while open
}

// DB opens transactions.
type DB interface {
	// InTx runs f in one transaction, which is rolled back if f fails or panics.
	InTx(ctx context.Context, f func(ctx context.Context, tx Tx) error) error
	// Ping reports whether the database answers.
	Ping(ctx context.Context) error
}

// Tx is a running transaction.
type Tx interface {
	// Savepoint runs f so that its failure undoes only its own work.
	Savepoint(ctx context.Context, f func(tx Tx) error) error
	CreateUser(ctx context.Context, u User) error
	// LockUser reads the user and makes other writers of the same user wait. Every write
	// transaction calls it first, which gives all of them one lock order.
	LockUser(ctx context.Context, id uuid.UUID) (User, error)
	// CreateProfile adds the learner profile with its defaults.
	CreateProfile(ctx context.Context, userID uuid.UUID) error
	CreateToken(ctx context.Context, t Token) error
	// TokenByHash finds a token by its hash, including revoked ones.
	TokenByHash(ctx context.Context, hash string) (Token, error)
	// TouchToken sets last_used_at to at if it is unset or at least every before at.
	TouchToken(ctx context.Context, id uuid.UUID, at time.Time, every time.Duration) error
	// RevokeTokens revokes the user's valid tokens with the label and returns how many.
	RevokeTokens(ctx context.Context, userID uuid.UUID, label string, at time.Time) (int, error)

	CreateSession(ctx context.Context, s Session) error
	// Session returns the user's session with the id; another user's session is ErrNotFound.
	Session(ctx context.Context, userID, id uuid.UUID) (Session, error)
	// LatestSession returns the user's most recent session with the status, by last activity.
	LatestSession(ctx context.Context, userID uuid.UUID, status string) (Session, error)
	// TouchSession records activity in an open session.
	TouchSession(ctx context.Context, id uuid.UUID, at time.Time) error
	// SetSessionMode changes the mode of a session.
	SetSessionMode(ctx context.Context, id uuid.UUID, mode string) error
	// EndSession sets status, end time and minutes.
	EndSession(ctx context.Context, id uuid.UUID, status string, endedAt time.Time, minutes int) error
	// OpenSessionsIdleSince lists the user's open sessions with no activity since before.
	OpenSessionsIdleSince(ctx context.Context, userID uuid.UUID, before time.Time) ([]Session, error)
	// PracticeDays lists the user's distinct local dates with a session that counts toward a
	// streak (ARCHITECTURE 9.6), oldest first.
	PracticeDays(ctx context.Context, userID uuid.UUID) ([]domain.Date, error)
}
