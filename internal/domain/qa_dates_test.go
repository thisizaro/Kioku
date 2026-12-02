package domain

import (
	"testing"
	"time"
)

// Start is the first instant of the day and the day has the length the zone gives it, in
// zones that fall back at midnight, have 30 or 45 minute offsets, or sit at UTC+14 and UTC-12.
func TestStartOfDayAcrossZones(t *testing.T) {
	for _, c := range []struct {
		zone string
		day  Date
		want string
		hrs  time.Duration
	}{
		{"America/Santiago", Date{2026, time.April, 4}, "2026-04-04T00:00:00-03:00", 25 * time.Hour},
		{"America/Santiago", Date{2026, time.April, 5}, "2026-04-05T00:00:00-04:00", 24 * time.Hour},
		{"America/New_York", Date{2026, time.March, 8}, "2026-03-08T00:00:00-05:00", 23 * time.Hour},
		{"America/New_York", Date{2026, time.November, 1}, "2026-11-01T00:00:00-04:00", 25 * time.Hour},
		{"America/Havana", Date{2026, time.March, 8}, "2026-03-08T01:00:00-04:00", 23 * time.Hour},
		{"Australia/Lord_Howe", Date{2026, time.October, 4}, "2026-10-04T00:00:00+10:30", 23*time.Hour + 30*time.Minute},
		{"Asia/Kathmandu", Date{2026, time.December, 9}, "2026-12-09T00:00:00+05:45", 24 * time.Hour},
		{"Pacific/Kiritimati", Date{2026, time.December, 9}, "2026-12-09T00:00:00+14:00", 24 * time.Hour},
		{"Etc/GMT+12", Date{2026, time.December, 9}, "2026-12-09T00:00:00-12:00", 24 * time.Hour},
		{"Asia/Kolkata", Date{2027, time.January, 1}, "2027-01-01T00:00:00+05:30", 24 * time.Hour},
	} {
		loc := zone(t, c.zone)
		got := c.day.Start(loc)
		if !got.Equal(at(t, c.want)) {
			t.Errorf("%s %s: %s, want %s", c.zone, c.day, got.In(loc).Format(time.RFC3339), c.want)
		}
		if n := c.day.AddDays(1).Start(loc).Sub(got); n != c.hrs {
			t.Errorf("%s %s: day is %s, want %s", c.zone, c.day, n, c.hrs)
		}
	}
}

func TestParseDateEdges(t *testing.T) {
	for s, ok := range map[string]bool{
		"2028-02-29": true, "2027-02-29": false, " 2027-03-01": false, "2027-03-01 ": false,
		"２０２７-03-01": false, "2027-3-1": false, "2027-13-01": false,
	} {
		if _, err := ParseDate(s); (err == nil) != ok {
			t.Errorf("%q: err %v, want ok=%v", s, err, ok)
		}
	}
}

func TestLocationNames(t *testing.T) {
	for name, ok := range map[string]bool{
		"UTC": true, "Asia/Calcutta": true, "utc": false, "asia/kolkata": false, "IST": false,
		"Asia/Kolkata/": false, "Asia/Kolkata\x00": false, "/etc/localtime": false,
	} {
		l, err := Location(name)
		if (err == nil) != ok || (ok && l == nil) {
			t.Errorf("%q: %v %v, want ok=%v", name, l, err, ok)
		}
	}
}
