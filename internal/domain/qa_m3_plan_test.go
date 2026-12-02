package domain

import "testing"

func TestQAM3CalendarWeekAndPace(t *testing.T) {
	start := Date{Year: 2026, Month: 12, Day: 28}
	for _, c := range []struct {
		today        Date
		current      int
		week, behind int
		pace         string
	}{
		{start.AddDays(-1), 1, 0, 0, "ahead"}, // a plan that starts later
		{start, 1, 1, 0, "on_track"},
		{start.AddDays(6), 1, 1, 0, "on_track"},
		{start.AddDays(7), 1, 2, 1, "behind"}, // across a year end
		{start.AddDays(7), 3, 2, 0, "ahead"},
		{start.AddDays(7*52 - 1), 1, 52, 51, "behind"},
		{start.AddDays(-400), 1, 0, 0, "ahead"},
	} {
		if got := CalendarWeek(start, c.today); got != c.week {
			t.Errorf("%s: week %d, want %d", c.today, got, c.week)
		}
		if pace, behind := Pace(c.current, start, c.today); pace != c.pace || behind != c.behind {
			t.Errorf("%s current %d: %s %d, want %s %d", c.today, c.current, pace, behind, c.pace, c.behind)
		}
	}
	if CurrentUnit(nil) != -1 || CurrentUnit([]string{"done", "upcoming", "done"}) != 1 {
		t.Error("current unit")
	}
}
