package domain

import (
	"testing"
	"time"
)

// The path from ARCHITECTURE 9.5: active, improving, fixed, active again.
func TestMistakeStateMachine(t *testing.T) {
	var m Mistake
	steps := []struct {
		kind, changed, status    string
		errors, streak, relapses int
	}{
		{"error", "new", "active", 1, 0, 0},
		{"error", "updated", "active", 2, 0, 0},
		{"correct_use", "updated", "improving", 2, 1, 0},
		{"error", "updated", "active", 3, 0, 0},
		{"correct_use", "updated", "improving", 3, 1, 0},
		{"correct_use", "updated", "improving", 3, 2, 0},
		{"correct_use", "fixed", "fixed", 3, 3, 0},
		{"correct_use", "updated", "fixed", 3, 4, 0},
		{"error", "relapsed", "active", 4, 0, 1},
	}
	exists := false
	day := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	for i, s := range steps {
		day = day.AddDate(0, 0, 1) // every step is on a new day and in a new lesson
		changed := m.Apply(s.kind, exists, day, time.UTC, day.String())
		exists = true
		if changed != s.changed || m.Status != s.status || m.Errors != s.errors || m.Streak != s.streak || m.Relapses != s.relapses {
			t.Fatalf("step %d (%s): %s %+v, want %s %s %d/%d/%d", i, s.kind, changed, m, s.changed, s.status, s.errors, s.streak, s.relapses)
		}
	}
}

func TestCorrectUseOfAnUnknownPatternIsIgnored(t *testing.T) {
	var m Mistake
	if got := m.Apply("correct_use", false, time.Now(), time.UTC, "s"); got != "ignored" || m != (Mistake{}) {
		t.Errorf("%s %+v", got, m)
	}
}

// A pattern is fixed by correct uses on three different local days, and one lesson counts
// once, so a burst of correct uses in one sitting proves nothing.
func TestMistakeFixNeedsThreeDays(t *testing.T) {
	ist := time.FixedZone("IST", 5*3600+1800)
	at := func(day, hour, min int) time.Time { return time.Date(2026, 12, day, hour, min, 0, 0, ist) }
	type use struct {
		at      time.Time
		session string
		changed string
		streak  int
	}
	tests := []struct {
		name string
		uses []use
	}{
		{"three in one lesson on one day", []use{
			{at(8, 10, 0), "a", "updated", 1}, {at(8, 10, 5), "a", "updated", 1}, {at(8, 10, 9), "a", "updated", 1}}},
		{"three lessons on one day", []use{
			{at(8, 9, 0), "a", "updated", 1}, {at(8, 13, 0), "b", "updated", 1}, {at(8, 20, 0), "c", "updated", 1}}},
		{"three days", []use{
			{at(8, 9, 0), "a", "updated", 1}, {at(9, 9, 0), "b", "updated", 2}, {at(10, 9, 0), "c", "fixed", 3}}},
		{"repeats in a lesson count once", []use{
			{at(8, 9, 0), "a", "updated", 1}, {at(8, 9, 1), "a", "updated", 1}, {at(9, 9, 0), "b", "updated", 2},
			{at(9, 9, 1), "b", "updated", 2}, {at(10, 9, 0), "c", "fixed", 3}}},
		{"one lesson across local midnight counts once", []use{
			{at(8, 23, 50), "a", "updated", 1}, {at(9, 0, 10), "a", "updated", 1}, {at(10, 0, 10), "b", "updated", 2}}},
		{"IST midnight, not UTC: 23:50 and 00:10 IST share a UTC day but are two local days", []use{
			{at(8, 23, 50), "a", "updated", 1}, {at(9, 0, 10), "b", "updated", 2}, {at(10, 0, 10), "c", "fixed", 3}}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := Mistake{Status: MistakeActive, Errors: 1}
			for i, u := range tt.uses {
				if got := m.Apply("correct_use", true, u.at, ist, u.session); got != u.changed || m.Streak != u.streak {
					t.Fatalf("use %d: %s streak %d, want %s %d", i, got, m.Streak, u.changed, u.streak)
				}
			}
		})
	}
}

// An error resets the count, including which days were already counted.
func TestMistakeErrorRestartsTheDays(t *testing.T) {
	m := Mistake{Status: MistakeActive, Errors: 1}
	d := func(day int) time.Time { return time.Date(2026, 12, day, 12, 0, 0, 0, time.UTC) }
	m.Apply("correct_use", true, d(8), time.UTC, "a")
	m.Apply("correct_use", true, d(9), time.UTC, "b")
	m.Apply("error", true, d(9).Add(time.Hour), time.UTC, "b")
	if got := m.Apply("correct_use", true, d(9).Add(2*time.Hour), time.UTC, "c"); got != "updated" || m.Streak != 1 {
		t.Errorf("%s %+v", got, m)
	}
}
