package srs

import (
	"errors"
	"math"
	"slices"
	"testing"
	"time"

	fsrs "github.com/open-spaced-repetition/go-fsrs/v4"

	"github.com/thisizaro/kioku/internal/domain"
)

var ist = must(domain.Location("Asia/Kolkata"))

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func at(s string) time.Time { return must(time.Parse(time.RFC3339, s)) }

func TestRatings(t *testing.T) {
	for result, want := range map[string]fsrs.Rating{"recalled": fsrs.Good, "recalled_with_hint": fsrs.Hard, "failed": fsrs.Again} {
		if got, err := RatingFor(result); err != nil || got != want {
			t.Errorf("%s: %v %v", result, got, err)
		}
	}
	for _, bad := range []string{"", "easy", "Recalled", "good"} {
		if _, err := RatingFor(bad); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
}

// The sequence in ARCHITECTURE 9.3, with fuzz off.
func TestIntervalsWithoutFuzz(t *testing.T) {
	s := newScheduler(false)
	c := NewCard(domain.Date{Year: 2026, Month: time.December, Day: 8}, ist)
	now := at("2026-12-09T10:00:00+05:30")
	for i, step := range []struct {
		result string
		days   int
	}{{"recalled", 3}, {"recalled", 14}, {"failed", 2}, {"recalled", 5}, {"recalled_with_hint", 10}, {"recalled", 20}} {
		next, log, err := s.Review(c, now, step.result, ist)
		if err != nil {
			t.Fatal(err)
		}
		if got := IntervalDays(next, ist); got != step.days || int(next.ScheduledDays) != step.days {
			t.Errorf("step %d: %d days (scheduled %d), want %d", i, got, next.ScheduledDays, step.days)
		}
		if log.Rating == fsrs.Easy || !log.Review.Equal(now) {
			t.Errorf("step %d: log %+v", i, log)
		}
		if next.Due.Location() != time.UTC || !next.LastReview.Equal(now) {
			t.Errorf("step %d: due %v, last review %v", i, next.Due, next.LastReview)
		}
		c, now = next, next.Due
	}
}

func TestNewCardIsDueTomorrow(t *testing.T) {
	today := domain.Date{Year: 2026, Month: time.December, Day: 8}
	c := NewCard(today, ist)
	if !c.Due.Equal(at("2026-12-09T00:00:00+05:30")) || c.State != fsrs.New {
		t.Errorf("%+v", c)
	}
	if DueBy(c, at("2026-12-08T23:59:59+05:30"), ist) {
		t.Error("a word added today is due today")
	}
	if !DueBy(c, at("2026-12-09T00:00:00+05:30"), ist) {
		t.Error("not due tomorrow")
	}
}

// go-fsrs counts days by UTC date. Two reviews at 05:00 and 06:00 IST on one local day would
// otherwise schedule differently, because the UTC date changes at 05:30 IST.
func TestDaysAreCountedInTheLearnersZone(t *testing.T) {
	s := newScheduler(false)
	first := must3(s.Review(NewCard(domain.Date{Year: 2026, Month: time.December, Day: 7}, ist), at("2026-12-08T04:00:00+05:30"), "recalled", ist))
	early := must3(s.Review(first, at("2026-12-11T05:00:00+05:30"), "recalled", ist))
	late := must3(s.Review(first, at("2026-12-11T06:00:00+05:30"), "recalled", ist))
	if early.ScheduledDays != late.ScheduledDays {
		t.Errorf("05:00 gives %d days, 06:00 gives %d", early.ScheduledDays, late.ScheduledDays)
	}
	if domain.LocalDate(early.Due, ist) != domain.LocalDate(late.Due, ist) {
		t.Errorf("due %v and %v", early.Due, late.Due)
	}
}

func must3(c Card, _ fsrs.ReviewLog, err error) Card { return must(c, err) }

func TestReviewTimedBeforeTheLastOne(t *testing.T) {
	s := newScheduler(false)
	c := must3(s.Review(NewCard(domain.Date{Year: 2026, Month: time.December, Day: 7}, ist), at("2026-12-08T10:00:00+05:30"), "recalled", ist))
	next, _, err := s.Review(c, c.LastReview.Add(-time.Second), "recalled", ist)
	if err != nil || next.LastReview.Before(c.LastReview) {
		t.Errorf("%v %v", next.LastReview, err)
	}
}

func TestUnknownResult(t *testing.T) {
	_, _, err := newScheduler(false).Review(NewCard(domain.Date{Year: 2026, Month: time.December, Day: 7}, ist), at("2026-12-08T10:00:00Z"), "easy", ist)
	var k *domain.KiokuError
	if !errors.As(err, &k) {
		t.Errorf("err = %v", err)
	}
}

func TestIntervalNeverExceedsAYear(t *testing.T) {
	for _, fuzz := range []bool{false, true} {
		s := newScheduler(fuzz)
		c := NewCard(domain.Date{Year: 2026, Month: time.January, Day: 1}, ist)
		now := c.Due
		for i := range 40 {
			next, _, err := s.Review(c, now, "recalled", ist)
			if err != nil {
				t.Fatal(err)
			}
			if next.ScheduledDays > MaxIntervalDays || IntervalDays(next, ist) > MaxIntervalDays {
				t.Fatalf("fuzz %v, review %d: %d days scheduled, %d to the due date", fuzz, i, next.ScheduledDays, IntervalDays(next, ist))
			}
			c, now = next, next.Due
		}
		if c.ScheduledDays < MaxIntervalDays-30 || (!fuzz && c.ScheduledDays != MaxIntervalDays) {
			t.Errorf("fuzz %v: did not settle near the cap, %d", fuzz, c.ScheduledDays)
		}
	}
}

func TestDefaultSchedulerFuzzes(t *testing.T) {
	s := NewScheduler()
	seen := map[uint64]bool{}
	c := NewCard(domain.Date{Year: 2026, Month: time.January, Day: 1}, ist)
	for i := range 30 { // same card, reviewed at different times, after a long streak
		next := c
		for range 5 {
			next = must3(s.Review(next, next.Due.Add(time.Duration(i)*time.Hour), "recalled", ist))
		}
		seen[next.ScheduledDays] = true
	}
	if len(seen) < 2 {
		t.Errorf("no spread: %v", seen)
	}
}

type item struct {
	name string
	card Card
}

func TestRank(t *testing.T) {
	now := at("2026-12-09T20:00:00+05:30")
	reviewed := func(days, stability float64, lapses uint64, dueHoursAgo float64) Card {
		return Card{
			State: fsrs.Review, Stability: stability, Lapses: lapses, Reps: 3,
			LastReview: now.Add(-time.Duration(days*24) * time.Hour), Due: now.Add(-time.Duration(dueHoursAgo) * time.Hour),
		}
	}
	items := []item{
		{"fresh", reviewed(1, 10, 0, 1)},
		{"at risk", reviewed(30, 2, 0, 1)},
		{"tie more lapses", reviewed(10, 5, 2, 1)},
		{"tie fewer lapses", reviewed(10, 5, 0, 1)},
		{"tie earlier due", reviewed(10, 5, 0, 30)},
		{"new", NewCard(domain.Date{Year: 2026, Month: time.December, Day: 8}, ist)},
	}
	got := Rank(items, func(i item) Card { return i.card }, now, 10)
	want := []string{"new", "at risk", "tie more lapses", "tie earlier due", "tie fewer lapses", "fresh"}
	for i, name := range want {
		if got[i].name != name {
			t.Fatalf("position %d: %s, want order %v", i, got[i].name, want)
		}
	}
	if n := len(Rank(items, func(i item) Card { return i.card }, now, 2)); n != 2 {
		t.Errorf("cap ignored: %d", n)
	}
	if n := len(Rank(items, func(i item) Card { return i.card }, now, 0)); n != 0 {
		t.Errorf("cap 0: %d", n)
	}
}

func TestSuggestedMode(t *testing.T) {
	for _, c := range []struct {
		card Card
		want string
	}{
		{Card{State: fsrs.Review, Stability: 21}, "woven"},
		{Card{State: fsrs.Review, Stability: 20.99}, "production"},
		{Card{State: fsrs.Relearning, Stability: 40}, "production"},
		{Card{State: fsrs.New}, "production"},
	} {
		if got := SuggestedMode(c.card); got != c.want {
			t.Errorf("%+v: %s", c.card, got)
		}
	}
}

func TestRetrievabilityBounds(t *testing.T) {
	r := Retrievability(Card{State: fsrs.Review, Stability: 5, LastReview: at("2026-12-01T00:00:00Z")}, at("2026-12-09T00:00:00Z"))
	if r <= 0 || r >= 1 || math.IsNaN(r) {
		t.Error(r)
	}
}

// The same reviews at the same local clock times must schedule identically in every zone.
func TestScheduleDependsOnlyOnLocalTimes(t *testing.T) {
	s := newScheduler(false)
	wall := []string{"2026-12-09T02:00:00", "2026-12-11T23:00:00", "2026-12-20T00:30:00", "2027-01-15T23:59:00"}
	var want []uint64
	for _, zone := range []string{"UTC", "Asia/Kolkata", "America/Los_Angeles", "Pacific/Kiritimati"} {
		loc := must(domain.Location(zone))
		c := NewCard(domain.Date{Year: 2026, Month: time.December, Day: 8}, loc)
		var got []uint64
		for _, w := range wall {
			now := must(time.ParseInLocation("2006-01-02T15:04:05", w, loc))
			c = must3(s.Review(c, now, "recalled", loc))
			got = append(got, c.ScheduledDays)
		}
		if want == nil {
			want = got
		} else if !slices.Equal(got, want) {
			t.Errorf("%s: %v, UTC gives %v", zone, got, want)
		}
	}
}
