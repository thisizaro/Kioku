package domain

import "testing"

func TestCurrentUnit(t *testing.T) {
	for _, c := range []struct {
		statuses []string
		want     int
	}{
		{[]string{"current", "upcoming"}, 0},
		{[]string{"done", "current", "upcoming"}, 1},
		{[]string{"done", "upcoming", "upcoming"}, 1}, // the lowest week not done, whatever its label
		{[]string{"done", "done"}, -1},
		{nil, -1},
	} {
		if got := CurrentUnit(c.statuses); got != c.want {
			t.Errorf("%v: got %d, want %d", c.statuses, got, c.want)
		}
	}
}

func TestPace(t *testing.T) {
	start := Date{Year: 2026, Month: 12, Day: 7}
	for _, c := range []struct {
		week   int
		today  Date
		pace   string
		behind int
	}{
		{1, start, "on_track", 0},
		{1, start.AddDays(6), "on_track", 0},
		{1, start.AddDays(7), "behind", 1},
		{1, start.AddDays(20), "behind", 2},
		{3, start.AddDays(7), "ahead", 0},
		{2, start.AddDays(-3), "ahead", 0}, // before the start the calendar week is 0
		{1, start.AddDays(-3), "ahead", 0},
	} {
		pace, behind := Pace(c.week, start, c.today)
		if pace != c.pace || behind != c.behind {
			t.Errorf("week %d on %s: got %s %d, want %s %d", c.week, c.today, pace, behind, c.pace, c.behind)
		}
	}
	if got := CalendarWeek(start, start.AddDays(-1)); got != 0 {
		t.Errorf("the day before the start is week %d", got)
	}
}
