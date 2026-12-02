package srs

import (
	"testing"
	"time"

	fsrs "github.com/open-spaced-repetition/go-fsrs/v4"

	"github.com/thisizaro/kioku/internal/domain"
)

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := domain.Location(name)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func reviewCard(last time.Time, stability float64, lapses uint64, due time.Time) Card {
	return Card{State: fsrs.Review, Stability: stability, Difficulty: 5, Reps: 3, Lapses: lapses, LastReview: last, Due: due}
}
