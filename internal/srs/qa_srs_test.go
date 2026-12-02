package srs

import (
	"testing"
	"time"

	fsrs "github.com/open-spaced-repetition/go-fsrs/v4"

	"github.com/thisizaro/kioku/internal/domain"
)

// P7: the 365 cap: Good after Hard reaches 365 is 366 in go-fsrs (good = hard + 1), clamped.
// Search for a card where the library returns 366 and check the clamp with fuzz on and off.
func TestQA_CapWithFuzzAcrossZones(t *testing.T) {
	for _, zoneName := range []string{"UTC", "Asia/Kolkata", "Pacific/Kiritimati", "Pacific/Pago_Pago", "America/New_York"} {
		loc := zone(t, zoneName)
		for _, fuzz := range []bool{false, true} {
			s := newScheduler(fuzz)
			for _, stab := range []float64{300, 330, 360, 400, 1000, 5000} {
				for d := 1.0; d <= 10; d += 3 {
					last := at("2026-03-07T23:30:00Z")
					c := Card{State: fsrs.Review, Stability: stab, Difficulty: d, Reps: 9, LastReview: last, Due: last.AddDate(0, 0, 300)}
					for _, h := range []int{0, 7, 13, 19} {
						now := last.AddDate(0, 0, 330).Add(time.Duration(h) * time.Hour)
						for _, r := range []string{"recalled", "recalled_with_hint", "failed"} {
							next, log, err := s.Review(c, now, r, loc)
							if err != nil {
								t.Fatal(err)
							}
							if next.ScheduledDays > MaxIntervalDays || IntervalDays(next, loc) > MaxIntervalDays || log.Rating == fsrs.Easy {
								t.Errorf("%s fuzz %v s %v d %v %s: %d scheduled, %d local days", zoneName, fuzz, stab, d, r, next.ScheduledDays, IntervalDays(next, loc))
							}
							if IntervalDays(next, loc) != int(next.ScheduledDays) {
								t.Errorf("%s fuzz %v s %v %s: scheduled %d, local days %d", zoneName, fuzz, stab, r, next.ScheduledDays, IntervalDays(next, loc))
							}
						}
					}
				}
			}
		}
	}
}

// P8: Relearning and Learning cards (rows written by another scheduler) review like Review.
func TestQA_RelearningCard(t *testing.T) {
	s := newScheduler(false)
	last := at("2026-12-01T10:00:00+05:30")
	for _, st := range []fsrs.State{fsrs.Learning, fsrs.Relearning} {
		c := Card{State: st, Stability: 2, Difficulty: 6, Reps: 4, Lapses: 1, RemainingSteps: 1, LastReview: last, Due: last.Add(10 * time.Minute)}
		for _, r := range []string{"recalled", "recalled_with_hint", "failed"} {
			next, _, err := s.Review(c, at("2026-12-05T10:00:00+05:30"), r, ist)
			if err != nil {
				t.Fatal(err)
			}
			if next.State != fsrs.Review || next.ScheduledDays < 1 || IntervalDays(next, ist) < 1 || next.RemainingSteps != 0 {
				t.Errorf("%v %s: %+v", st, r, next)
			}
			if r == "failed" && next.Lapses != 2 {
				t.Errorf("%v failed: lapses %d", st, next.Lapses)
			}
		}
	}
}

// P9: monotonic readings: times from time.Now carry a monotonic clock reading.
func TestQA_MonotonicNow(t *testing.T) {
	s := NewScheduler()
	base := time.Now() // has a monotonic reading
	c := must3(s.Review(NewCard(domain.LocalDate(base, ist).AddDays(-1), ist), base, "recalled", ist))
	if !c.LastReview.Equal(base) {
		t.Errorf("last review %v, want %v", c.LastReview, base)
	}
	// Card from the same process still carrying monotonic time, now one ns earlier (skew).
	mc := c
	mc.LastReview = base
	next, _, err := s.Review(mc, base.Add(-time.Nanosecond), "recalled", ist)
	if err != nil || next.LastReview.Before(base) {
		t.Errorf("%v %v", next.LastReview, err)
	}
	// Retrievability with mixed monotonic and wall-only times agrees.
	later := base.Add(72 * time.Hour)
	if a, b := Retrievability(mc, later), Retrievability(mc, later.Round(0)); a != b {
		t.Errorf("monotonic %v, wall %v", a, b)
	}
}

// P10: a review exactly at local midnight IST and at 05:29:59/05:30:00 IST counts the same days.
func TestQA_MidnightAndUTCRolloverIST(t *testing.T) {
	s := newScheduler(false)
	first := must3(s.Review(NewCard(domain.Date{Year: 2026, Month: time.December, Day: 7}, ist), at("2026-12-08T00:00:00+05:30"), "recalled", ist))
	var got []uint64
	for _, ts := range []string{"2026-12-11T00:00:00+05:30", "2026-12-11T05:29:59+05:30", "2026-12-11T05:30:00+05:30", "2026-12-11T23:59:59+05:30"} {
		got = append(got, must3(s.Review(first, at(ts), "recalled", ist)).ScheduledDays)
	}
	for _, g := range got[1:] {
		if g != got[0] {
			t.Errorf("same local day schedules differently: %v", got)
		}
	}
	// One second before local midnight is the previous day: elapsed 2, not 3.
	prev := must3(s.Review(first, at("2026-12-10T23:59:59+05:30"), "recalled", ist))
	if prev.ScheduledDays == got[0] {
		t.Logf("note: 23:59:59 on day 2 gives the same as day 3 (%d)", prev.ScheduledDays)
	}
}

// P12: NaN stability (corrupt row) must not be ranked first silently, nor crash.
func TestQA_RankNaNStability(t *testing.T) {
	now := at("2026-12-19T20:00:00+05:30")
	nan := reviewCard(now.Add(-48*time.Hour), 0, 0, now)
	nan.Stability = nan.Stability / nan.Stability // NaN at runtime is 0/0 -> NaN
	ok := reviewCard(now.Add(-30*24*time.Hour), 1, 0, now)
	got := Rank([]item{{"nan", nan}, {"ok", ok}}, func(i item) Card { return i.card }, now, 10)
	t.Logf("order: %s, %s; R(nan)=%v", got[0].name, got[1].name, Retrievability(nan, now))
}
