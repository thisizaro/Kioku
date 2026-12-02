package domain

import "slices"

// Streak is a learner's run of practice days.
type Streak struct {
	Current        int  // consecutive days ending today, or yesterday if today has no practice yet
	Longest        int  // longest run ever
	PracticedToday bool // today already counts
}

// StreakOf computes the streak from practice days, in any order, as of the learner's today.
// A streak stays alive until local midnight: practice yesterday but not yet today keeps it.
// Days after today, which a wrong clock could produce, are ignored.
func StreakOf(days []Date, today Date) Streak {
	var past []Date
	for _, d := range days {
		if !today.Before(d) && !slices.Contains(past, d) {
			past = append(past, d)
		}
	}
	slices.SortFunc(past, func(a, b Date) int { return a.Sub(b) })
	var s Streak
	run := 0
	for i, d := range past {
		if i > 0 && d.Sub(past[i-1]) == 1 {
			run++
		} else {
			run = 1
		}
		s.Longest = max(s.Longest, run)
	}
	if n := len(past); n > 0 {
		last := past[n-1]
		s.PracticedToday = last == today
		if s.PracticedToday || last == today.AddDays(-1) {
			s.Current = run
		}
	}
	return s
}
