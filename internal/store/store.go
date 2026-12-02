// Package store defines how Kioku reads and writes its data. Business logic depends on these
// interfaces; only store/postgres knows the database driver.
package store

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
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
}
