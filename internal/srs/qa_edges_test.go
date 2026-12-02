package srs

import (
	"testing"
	"time"

	fsrs "github.com/open-spaced-repetition/go-fsrs/v4"

	"github.com/thisizaro/kioku/internal/domain"
)

// P1: Rank must not panic on a negative limit; it already clamps the slice bound.
func TestQA_RankNegativeLimit(t *testing.T) {
	now := at("2026-12-09T20:00:00+05:30")
	items := []item{{"a", reviewCard(now.Add(-48*time.Hour), 5, 0, now)}}
	defer func() {
		if r := recover(); r != nil {
			t.Fatalf("Rank(limit=-1) panicked: %v", r)
		}
	}()
	if got := Rank(items, func(i item) Card { return i.card }, now, -1); len(got) != 0 {
		t.Errorf("got %d", len(got))
	}
}

// P2: ARCHITECTURE 9.2 ranks by f.Retrievability (whole elapsed days), then lapses DESC.
// Two words with the same stability reviewed on the same day an hour apart are a tie in the
// library, so the one with more lapses must come first.
func TestQA_RankTieUsesLibraryRetrievability(t *testing.T) {
	now := at("2026-12-19T20:00:00+05:30")
	f := fsrs.NewFSRS(fsrs.DefaultParam())
	a := reviewCard(at("2026-12-09T09:00:00+05:30"), 5, 0, now.Add(-time.Hour))
	b := reviewCard(at("2026-12-09T10:00:00+05:30"), 5, 3, now.Add(-time.Hour))
	ra, _ := f.Retrievability(a, now)
	rb, _ := f.Retrievability(b, now)
	t.Logf("library R a=%v b=%v; srs R a=%v b=%v", ra, rb, Retrievability(a, now), Retrievability(b, now))
	got := Rank([]item{{"a lapses 0", a}, {"b lapses 3", b}}, func(i item) Card { return i.card }, now, 10)
	if got[0].name != "b lapses 3" {
		t.Errorf("order %s, %s: sub-day elapsed time overrides the lapses tie-break", got[0].name, got[1].name)
	}
}

// P3: a reviewed card with zero LastReview (bad row) has R 0 in the library; srs gives > 0.
func TestQA_RetrievabilityZeroLastReview(t *testing.T) {
	now := at("2026-12-19T20:00:00+05:30")
	c := Card{State: fsrs.Review, Stability: 5, Difficulty: 5}
	lib, _ := fsrs.NewFSRS(fsrs.DefaultParam()).Retrievability(c, now)
	if got := Retrievability(c, now); got != lib {
		t.Errorf("srs %v, library %v", got, lib)
	}
}

// P4: review in the second 01:xx of a DST fall-back, 20 real minutes after a review in the
// first 01:xx. Instants are in order, so the review must succeed.
func TestQA_FoldSecondReviewAfterFirst(t *testing.T) {
	ny := zone(t, "America/New_York")
	s := newScheduler(false)
	first := at("2026-11-01T01:50:00-04:00")  // EDT
	second := at("2026-11-01T01:10:00-05:00") // EST, 20 minutes later
	if !second.After(first) {
		t.Fatal("setup")
	}
	c := must3(s.Review(NewCard(domain.Date{Year: 2026, Month: time.October, Day: 20}, ny), first, "recalled", ny))
	if _, _, err := s.Review(c, second, "recalled", ny); err != nil {
		t.Errorf("review 20 minutes later rejected: %v", err)
	}
}

// P5: LastReview and log.Review must be the review instant, also in the second 01:xx.
func TestQA_FoldLastReviewIsTheInstant(t *testing.T) {
	ny := zone(t, "America/New_York")
	s := newScheduler(false)
	now := at("2026-11-01T01:30:00-05:00") // second 01:30 (EST)
	next, log, err := s.Review(NewCard(domain.Date{Year: 2026, Month: time.October, Day: 20}, ny), now, "recalled", ny)
	if err != nil {
		t.Fatal(err)
	}
	if !next.LastReview.Equal(now) || !log.Review.Equal(now) {
		t.Errorf("review at %v stored as last review %v, log %v", now, next.LastReview, log.Review)
	}
}

// P6: a due wall time that falls in a midnight DST gap must stay on the scheduled local day.
func TestQA_DueInMidnightGapStaysOnDay(t *testing.T) {
	for _, tc := range []struct{ zone, now string }{
		{"America/Santiago", "2026-09-03T00:30:00"}, // gap 2026-09-06 00:00 -> 01:00
		{"Africa/Cairo", "2026-04-21T00:30:00"},     // gap 2026-04-24 00:00 -> 01:00 (last Fri Apr)
		{"America/Havana", "2026-03-05T00:30:00"},   // gap 2026-03-08 00:00 -> 01:00
		{"America/New_York", "2026-03-05T02:30:00"}, // gap 2026-03-08 02:00 -> 03:00
		{"Asia/Beirut", "2026-03-26T00:30:00"},      // gap 2026-03-29 00:00 -> 01:00
	} {
		loc := zone(t, tc.zone)
		now, err := time.ParseInLocation("2006-01-02T15:04:05", tc.now, loc)
		if err != nil {
			t.Fatal(err)
		}
		s := newScheduler(false)
		// Rated Good on a New card: 3 days without fuzz.
		next, _, err := s.Review(NewCard(domain.LocalDate(now, loc).AddDays(-1), loc), now, "recalled", loc)
		if err != nil {
			t.Fatal(err)
		}
		if got := IntervalDays(next, loc); got != int(next.ScheduledDays) {
			t.Errorf("%s at %s: scheduled %d days, due %v local is %d local days away",
				tc.zone, tc.now, next.ScheduledDays, next.Due.In(loc), got)
		}
	}
}

// P11: IntervalDays on a card never reviewed (LastReview zero).
func TestQA_IntervalDaysNewCard(t *testing.T) {
	c := NewCard(domain.Date{Year: 2026, Month: time.December, Day: 8}, ist)
	if got := IntervalDays(c, ist); got < 0 || got > MaxIntervalDays {
		t.Errorf("IntervalDays of a new card = %d", got)
	}
}

func TestNewCardRetrievabilityIsZero(t *testing.T) {
	c := NewCard(domain.Date{Year: 2026, Month: time.December, Day: 8}, ist)
	if r := Retrievability(c, at("2026-12-19T20:00:00+05:30")); r != 0 {
		t.Errorf("got %v", r)
	}
}
