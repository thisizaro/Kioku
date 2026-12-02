package domain

// Mistake pattern statuses.
const (
	MistakeActive    = "active"
	MistakeImproving = "improving"
	MistakeFixed     = "fixed"
)

// correctToFix is how many correct uses in a row mark a pattern fixed (PRD AC-8.2).
const correctToFix = 3

// Mistake is the state of one recurring error pattern (ARCHITECTURE 9.5).
type Mistake struct {
	Status   string
	Errors   int
	Streak   int // correct uses since the last error
	Relapses int
}

// Apply records one event, "error" or "correct_use", and reports what changed: new, updated,
// fixed, relapsed or ignored. exists says whether the pattern was logged before; a correct
// use of a pattern never logged is ignored, because there is nothing to fix.
func (m *Mistake) Apply(kind string, exists bool) string {
	if kind == "correct_use" {
		if !exists {
			return "ignored"
		}
		m.Streak++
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
	m.Status = MistakeActive
	return changed
}
