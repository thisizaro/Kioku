package domain

import (
	"testing"
	"time"
)

// Sub goes through time.Duration, which saturates near 292 years, while ParseDate accepts
// any year from 0000 to 9999.
func TestDateSubSaturates(t *testing.T) {
	for _, c := range []struct {
		a, b Date
	}{
		{Date{2400, time.January, 1}, Date{2026, time.December, 2}},
		{Date{9999, time.December, 31}, Date{2026, time.December, 2}},
		{Date{0, time.January, 1}, Date{2026, time.December, 2}},
	} {
		n, d := 0, c.b
		step := 1
		if c.a.Before(c.b) {
			step = -1
		}
		for d != c.a {
			d = d.AddDays(step)
			n += step
		}
		if got := c.a.Sub(c.b); got != n {
			t.Errorf("%s - %s: got %d, want %d", c.a, c.b, got, n)
		}
	}
}
