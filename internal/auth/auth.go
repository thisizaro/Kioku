// Package auth issues and checks access tokens. A token is 32 random bytes; only its
// HMAC-SHA256 under a server-side pepper is stored, so a database leak reveals no token.
package auth

import (
	"cmp"
	"context"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/thisizaro/kioku/internal/clock"
	"github.com/thisizaro/kioku/internal/domain"
	"github.com/thisizaro/kioku/internal/store"
)

// Token labels. Each purpose has its own token, so revoking one leaves the other working.
const (
	LabelConnector = "claude-connector"
	LabelDashboard = "dashboard"
)

const touchEvery = time.Minute

// ErrUnauthorized means the token is unknown or revoked. Callers do not say which.
var ErrUnauthorized = errors.New("unauthorized")

// Generate returns a new token: 32 random bytes, base64url without padding (43 characters).
func Generate() (string, error) {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("generate token: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

// Hash is the stored form of a token: hex(HMAC-SHA256(pepper, token)).
func Hash(pepper, token string) string {
	m := hmac.New(sha256.New, []byte(pepper))
	m.Write([]byte(token))
	return hex.EncodeToString(m.Sum(nil))
}

// Service manages users' tokens.
type Service struct {
	DB      store.DB
	Pepper  string
	Clock   clock.Clock
	Timeout time.Duration // for one lookup, default 8s: room for Neon to wake, under the 25s tool deadline
}

// tokenShape is what Generate produces. Anything else is refused before the database.
var tokenShape = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

// Resolve returns the user a token with the given label belongs to. Lookup is by hash, a
// single indexed equality on a high-entropy value, so it leaks nothing through timing.
func (s *Service) Resolve(ctx context.Context, token, label string) (uuid.UUID, error) {
	if !tokenShape.MatchString(token) {
		return uuid.UUID{}, ErrUnauthorized
	}
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(s.Timeout, 8*time.Second))
	defer cancel()
	var user uuid.UUID
	err := s.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		tok, err := tx.TokenByHash(ctx, Hash(s.Pepper, token))
		if errors.Is(err, store.ErrNotFound) || (err == nil && (!tok.RevokedAt.IsZero() || tok.Label != label)) {
			return ErrUnauthorized
		}
		if err != nil {
			return err
		}
		user = tok.UserID
		now := s.Clock.Now()
		if !tok.LastUsedAt.IsZero() && tok.LastUsedAt.After(now.Add(-touchEvery)) {
			return nil // fresh enough: no write
		}
		return tx.TouchToken(ctx, tok.ID, now, touchEvery)
	})
	if err != nil {
		return uuid.UUID{}, fmt.Errorf("resolve token: %w", err)
	}
	return user, nil
}

// LabelResolver resolves tokens of one label.
type LabelResolver struct {
	s     *Service
	label string
}

// ForLabel returns a resolver that accepts only tokens with the label, so a dashboard token
// cannot open the MCP endpoint.
func (s *Service) ForLabel(label string) LabelResolver { return LabelResolver{s, label} }

// Resolve implements the HTTP server's resolver.
func (r LabelResolver) Resolve(ctx context.Context, token string) (uuid.UUID, error) {
	return r.s.Resolve(ctx, token, r.label)
}

// CreateUser adds a learner with a profile and one token per label, in one transaction, and
// returns the raw tokens. They are shown once and cannot be recovered.
func (s *Service) CreateUser(ctx context.Context, name, timezone string) (uuid.UUID, map[string]string, error) {
	if n := utf8.RuneCountInString(name); n < 1 || n > 80 {
		return uuid.UUID{}, nil, &domain.KiokuError{Field: "name", Message: "must be 1 to 80 characters"}
	}
	if _, err := domain.Location(timezone); err != nil {
		return uuid.UUID{}, nil, &domain.KiokuError{Field: "timezone", Message: err.Error()}
	}
	u := store.User{ID: uuid.New(), DisplayName: name, Timezone: timezone, CreatedAt: s.Clock.Now()}
	tokens := map[string]string{}
	err := s.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if err := tx.CreateUser(ctx, u); err != nil {
			return err
		}
		if err := tx.CreateProfile(ctx, u.ID); err != nil {
			return err
		}
		for _, label := range []string{LabelConnector, LabelDashboard} {
			tok, err := s.issue(ctx, tx, u.ID, label)
			if err != nil {
				return err
			}
			tokens[label] = tok
		}
		return nil
	})
	if err != nil {
		return uuid.UUID{}, nil, fmt.Errorf("create user: %w", err)
	}
	return u.ID, tokens, nil
}

// Rotate revokes the user's tokens with the label and issues a new one.
func (s *Service) Rotate(ctx context.Context, userID uuid.UUID, label string) (string, error) {
	if err := checkLabel(label); err != nil {
		return "", err
	}
	var token string
	err := s.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.LockUser(ctx, userID); err != nil {
			return err
		}
		if _, err := tx.RevokeTokens(ctx, userID, label, s.Clock.Now()); err != nil {
			return err
		}
		var err error
		token, err = s.issue(ctx, tx, userID, label)
		return err
	})
	if err != nil {
		return "", fmt.Errorf("rotate token: %w", err)
	}
	return token, nil
}

// Revoke revokes the user's tokens with the label and returns how many there were.
func (s *Service) Revoke(ctx context.Context, userID uuid.UUID, label string) (int, error) {
	if err := checkLabel(label); err != nil {
		return 0, err
	}
	var n int
	err := s.DB.InTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if _, err := tx.LockUser(ctx, userID); err != nil {
			return err
		}
		var err error
		n, err = tx.RevokeTokens(ctx, userID, label, s.Clock.Now())
		return err
	})
	if err != nil {
		return 0, fmt.Errorf("revoke token: %w", err)
	}
	return n, nil
}

func (s *Service) issue(ctx context.Context, tx store.Tx, userID uuid.UUID, label string) (string, error) {
	token, err := Generate()
	if err != nil {
		return "", err
	}
	t := store.Token{ID: uuid.New(), UserID: userID, Label: label, Hash: Hash(s.Pepper, token), CreatedAt: s.Clock.Now()}
	if err := tx.CreateToken(ctx, t); err != nil {
		return "", err
	}
	return token, nil
}

func checkLabel(label string) error {
	if label != LabelConnector && label != LabelDashboard {
		return &domain.KiokuError{Field: "label", Message: "must be " + LabelConnector + " or " + LabelDashboard}
	}
	return nil
}

type userKey struct{}

// WithUser records the authenticated user in the context.
func WithUser(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, userKey{}, id)
}

// UserID returns the authenticated user, if any.
func UserID(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(userKey{}).(uuid.UUID)
	return id, ok
}
