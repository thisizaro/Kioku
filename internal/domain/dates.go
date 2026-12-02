package domain

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"time"
)

// Date is a calendar day in the learner's time zone. All day rules (today, due today,
// streaks) use it; UTC days would make "today" change at 05:30 in India.
type Date struct {
	Year  int
	Month time.Month
	Day   int
}

// LocalDate is the learner's calendar day at instant t.
func LocalDate(t time.Time, loc *time.Location) Date {
	y, m, d := t.In(loc).Date()
	return Date{y, m, d}
}

// ParseDate reads YYYY-MM-DD.
func ParseDate(s string) (Date, error) {
	t, err := time.Parse(time.DateOnly, s)
	if err != nil {
		return Date{}, fmt.Errorf("a date must look like 2027-03-01: %w", err)
	}
	return LocalDate(t, time.UTC), nil
}

func (d Date) String() string { return fmt.Sprintf("%04d-%02d-%02d", d.Year, d.Month, d.Day) }

func (d Date) noonUTC() time.Time { return time.Date(d.Year, d.Month, d.Day, 12, 0, 0, 0, time.UTC) }

// AddDays moves by whole calendar days.
func (d Date) AddDays(n int) Date { return LocalDate(d.noonUTC().AddDate(0, 0, n), time.UTC) }

// Sub is the number of calendar days from e to d. It counts in Unix seconds, which unlike
// time.Duration does not overflow for distant years.
func (d Date) Sub(e Date) int { return int((d.noonUTC().Unix() - e.noonUTC().Unix()) / 86400) }

// Weekday is the day of the week.
func (d Date) Weekday() time.Weekday { return d.noonUTC().Weekday() }

// Before reports whether d is earlier than e.
func (d Date) Before(e Date) bool { return d.Sub(e) < 0 }

// Start is the first instant of the day in loc. Where clocks jump forward at midnight, that
// is 01:00 local time, so it is searched for instead of built with time.Date.
func (d Date) Start(loc *time.Location) time.Time {
	from := time.Date(d.Year, d.Month, d.Day, 0, 0, 0, 0, time.UTC).Add(-26 * time.Hour)
	const window = 52 * 60 * 60 // seconds; every zone's midnight lies within ±26 hours of UTC's
	i := sort.Search(window, func(s int) bool {
		return !LocalDate(from.Add(time.Duration(s)*time.Second), loc).Before(d)
	})
	return from.Add(time.Duration(i) * time.Second)
}

var (
	locations   sync.Map // name to *time.Location
	errNoZone   = errors.New("time zone must be an IANA name such as Asia/Kolkata")
	notLearners = map[string]bool{"": true, "Local": true}
)

// Location loads a learner's time zone by IANA name and caches it.
func Location(name string) (*time.Location, error) {
	if notLearners[name] { // these load in Go but mean the server's zone, not the learner's
		return nil, errNoZone
	}
	if l, ok := locations.Load(name); ok {
		return l.(*time.Location), nil
	}
	l, err := time.LoadLocation(name)
	if err != nil {
		return nil, errNoZone
	}
	locations.Store(name, l)
	return l, nil
}
