package domain

import (
	"testing"
	"time"
)

func TestStreak(t *testing.T) {
	d := func(day int) Date { return Date{2026, time.December, day} }
	for name, c := range map[string]struct {
		days  []Date
		today Date
		want  Streak
	}{
		"nothing":                 {nil, d(9), Streak{}},
		"today only":              {[]Date{d(9)}, d(9), Streak{Current: 1, Longest: 1, PracticedToday: true}},
		"alive until midnight":    {[]Date{d(7), d(8)}, d(9), Streak{Current: 2, Longest: 2}},
		"broken after a free day": {[]Date{d(7), d(8)}, d(10), Streak{Current: 0, Longest: 2}},
		"run ending today":        {[]Date{d(1), d(2), d(3), d(7), d(8), d(9)}, d(9), Streak{Current: 3, Longest: 3, PracticedToday: true}},
		"longest in the past":     {[]Date{d(1), d(2), d(3), d(4), d(8)}, d(9), Streak{Current: 1, Longest: 4}},
		"duplicates and disorder": {[]Date{d(8), d(7), d(8), d(9)}, d(9), Streak{Current: 3, Longest: 3, PracticedToday: true}},
		"day in the future":       {[]Date{d(8), d(10)}, d(9), Streak{Current: 1, Longest: 1}},
		"across a year":           {[]Date{{2026, time.December, 31}, {2027, time.January, 1}}, Date{2027, time.January, 1}, Streak{Current: 2, Longest: 2, PracticedToday: true}},
	} {
		if got := StreakOf(c.days, c.today); got != c.want {
			t.Errorf("%s: %+v, want %+v", name, got, c.want)
		}
	}
}
