package domain

import "testing"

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
	for i, s := range steps {
		changed := m.Apply(s.kind, exists)
		exists = true
		if changed != s.changed || m.Status != s.status || m.Errors != s.errors || m.Streak != s.streak || m.Relapses != s.relapses {
			t.Fatalf("step %d (%s): %s %+v, want %s %s %d/%d/%d", i, s.kind, changed, m, s.changed, s.status, s.errors, s.streak, s.relapses)
		}
	}
}

func TestCorrectUseOfAnUnknownPatternIsIgnored(t *testing.T) {
	var m Mistake
	if got := m.Apply("correct_use", false); got != "ignored" || m != (Mistake{}) {
		t.Errorf("%s %+v", got, m)
	}
}
