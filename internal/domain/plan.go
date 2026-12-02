package domain

// Course plan rules (ARCHITECTURE 9.8).

// CurrentUnit returns the index of the lowest week that is not done, given unit statuses in
// week order, or -1 when every unit is done.
func CurrentUnit(statuses []string) int {
	for i, s := range statuses {
		if s != "done" {
			return i
		}
	}
	return -1
}

// CalendarWeek is the plan week that today falls in: floor((today - start) / 7) + 1. Days
// before the start are week 0.
func CalendarWeek(start, today Date) int {
	days := today.Sub(start)
	if days < 0 {
		return 0
	}
	return days/7 + 1
}

// Pace compares the current unit's week with the calendar week: ahead, on_track or behind,
// with the number of weeks behind.
func Pace(currentWeek int, start, today Date) (string, int) {
	switch d := currentWeek - CalendarWeek(start, today); {
	case d > 0:
		return "ahead", 0
	case d == 0:
		return "on_track", 0
	default:
		return "behind", -d
	}
}
