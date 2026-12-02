package domain

import (
	"sync"
	"testing"
	"time"
)

func at(t *testing.T, s string) time.Time {
	t.Helper()
	v, err := time.Parse(time.RFC3339, s)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func zone(t *testing.T, name string) *time.Location {
	t.Helper()
	l, err := Location(name)
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestLocalDayFollowsTheLearner(t *testing.T) {
	ist := zone(t, "Asia/Kolkata")
	for s, want := range map[string]string{
		"2026-12-08T23:50:00+05:30": "2026-12-08",
		"2026-12-09T00:10:00+05:30": "2026-12-09",
		"2026-12-08T18:29:59Z":      "2026-12-08",
		"2026-12-08T18:30:00Z":      "2026-12-09",
		"2026-12-31T23:59:59+05:30": "2026-12-31",
	} {
		if got := LocalDate(at(t, s), ist); got.String() != want {
			t.Errorf("%s: %s, want %s", s, got, want)
		}
	}
}

func TestDueTodayBoundary(t *testing.T) {
	ist := zone(t, "Asia/Kolkata")
	due := at(t, "2026-12-09T01:00:00+05:30")
	for now, want := range map[string]bool{
		"2026-12-09T00:05:00+05:30": true, "2026-12-08T23:55:00+05:30": false, "2026-12-08T10:00:00+05:30": false,
	} {
		end := LocalDate(at(t, now), ist).AddDays(1).Start(ist)
		if got := due.Before(end); got != want {
			t.Errorf("at %s due=%v, want %v", now, got, want)
		}
	}
}

func TestDateArithmetic(t *testing.T) {
	d := Date{2026, time.December, 31}
	if got := d.AddDays(1).String(); got != "2027-01-01" {
		t.Error(got)
	}
	if got := (Date{2028, time.March, 1}).AddDays(-1).String(); got != "2028-02-29" {
		t.Error(got)
	}
	if got := d.AddDays(1).Sub(d); got != 1 {
		t.Error(got)
	}
	// Across a DST change a local day has 23 or 25 hours: days are counted, not hours.
	if got := (Date{2026, time.November, 2}).Sub(Date{2026, time.October, 31}); got != 2 {
		t.Error(got)
	}
	if got := (Date{2026, time.December, 8}).Weekday(); got != time.Tuesday {
		t.Error(got)
	}
}

// In these zones midnight itself is skipped on the day the clocks go forward.
func TestStartOfDayWhenMidnightDoesNotExist(t *testing.T) {
	for _, c := range []struct {
		zone string
		day  Date
		want string
	}{
		{"America/Santiago", Date{2026, time.September, 6}, "2026-09-06T01:00:00-03:00"},
		{"Africa/Cairo", Date{2026, time.April, 24}, "2026-04-24T01:00:00+03:00"},
		{"Asia/Kolkata", Date{2026, time.December, 9}, "2026-12-09T00:00:00+05:30"},
	} {
		loc := zone(t, c.zone)
		got := c.day.Start(loc)
		if !got.Equal(at(t, c.want)) {
			t.Errorf("%s %s: %s, want %s", c.zone, c.day, got.In(loc).Format(time.RFC3339), c.want)
		}
		if LocalDate(got, loc) != c.day || LocalDate(got.Add(-time.Second), loc) != c.day.AddDays(-1) {
			t.Errorf("%s %s: %s is not the first instant of the day", c.zone, c.day, got)
		}
	}
}

func TestParseDate(t *testing.T) {
	if d, err := ParseDate("2027-03-01"); err != nil || d != (Date{2027, time.March, 1}) {
		t.Errorf("%v %v", d, err)
	}
	for _, s := range []string{"", "2027-02-30", "01-03-2027", "2027-03-01T00:00:00Z"} {
		if _, err := ParseDate(s); err == nil {
			t.Errorf("%q accepted", s)
		}
	}
}

func TestLocation(t *testing.T) {
	// "Local" and "" load in Go but mean the server's zone or UTC, never the learner's.
	for _, name := range []string{"", "Local", "Mars/Olympus", "../etc/passwd", "IST "} {
		if _, err := Location(name); err == nil {
			t.Errorf("%q accepted", name)
		}
	}
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			if l, err := Location("Asia/Kolkata"); err != nil || l.String() != "Asia/Kolkata" {
				t.Errorf("%v %v", l, err)
			}
		})
	}
	wg.Wait()
}
