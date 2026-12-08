package domain

import "time"

// Mistake pattern statuses.
const (
	MistakeActive    = "active"
	MistakeImproving = "improving"
	MistakeFixed     = "fixed"
)

// correctToFix is how many counted correct uses in a row mark a pattern fixed (PRD AC-8.2).
// A correct use counts only on a local day that has no counted use yet, and at most once
// per lesson, so one sitting cannot fix a pattern.
const correctToFix = 3

// Mistake is the state of one recurring error pattern (ARCHITECTURE 9.5).
type Mistake struct {
	Status   string
	Errors   int
	Streak   int // counted correct uses since the last error
	Relapses int

	// LastCorrect and LastSession are the time and lesson of the latest counted correct use;
	// they are zero after an error, which restarts the count.
	LastCorrect time.Time
	LastSession string
}

// counts reports whether a correct use at the given time, in the given lesson, adds to the streak.
func (m *Mistake) counts(at time.Time, loc *time.Location, session string) bool {
	if m.LastCorrect.IsZero() {
		return true
	}
	return LocalDate(at, loc) != LocalDate(m.LastCorrect, loc) && session != m.LastSession
}

// Apply records one event, "error" or "correct_use", and reports what changed: new, updated,
// fixed, relapsed or ignored. exists says whether the pattern was logged before; a correct
// use of a pattern never logged is ignored, because there is nothing to fix. at, loc and
// session say when and in which lesson the event happened; days are the learner's local days.
func (m *Mistake) Apply(kind string, exists bool, at time.Time, loc *time.Location, session string) string {
	if kind == "correct_use" {
		if !exists {
			return "ignored"
		}
		if !m.counts(at, loc, session) {
			return "updated"
		}
		m.Streak++
		m.LastCorrect, m.LastSession = at, session
		if m.Status != MistakeFixed && m.Streak >= correctToFix {
			m.Status = MistakeFixed
			return "fixed"
		}
		if m.Status == MistakeActive {
			m.Status = MistakeImproving
		}
		return "updated"
	}
	changed := "updated"
	switch {
	case !exists:
		changed = "new"
	case m.Status == MistakeFixed:
		m.Relapses++
		changed = "relapsed"
	}
	m.Errors++
	m.Streak = 0
	m.LastCorrect, m.LastSession = time.Time{}, ""
	m.Status = MistakeActive
	return changed
}
