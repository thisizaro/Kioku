// Package clock supplies the current time, so tests can control it.
package clock

import "time"

// Clock tells the current time in UTC. Times are truncated to microseconds, the precision
// Postgres stores, so a value read back equals the value written.
type Clock interface {
	Now() time.Time
}

// Real is the system clock.
type Real struct{}

// Now returns the current time.
func (Real) Now() time.Time { return normal(time.Now()) }

type fixed time.Time

// Fixed returns a clock that always shows t.
func Fixed(t time.Time) Clock { return fixed(normal(t)) }

func (f fixed) Now() time.Time { return time.Time(f) }

func normal(t time.Time) time.Time { return t.UTC().Truncate(time.Microsecond) }

// Millis is the time since start in milliseconds. A clock step backwards gives 0.
func Millis(c Clock, start time.Time) int64 {
	return max(0, c.Now().Sub(start).Milliseconds())
}
