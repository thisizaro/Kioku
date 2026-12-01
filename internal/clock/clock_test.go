package clock

import (
	"testing"
	"time"
)

func TestRealIsUTCAndMicrosecond(t *testing.T) {
	before := time.Now().Add(-time.Millisecond)
	got := Real{}.Now()
	if got.Location() != time.UTC || got.Nanosecond()%1000 != 0 {
		t.Errorf("got %v", got)
	}
	if got.Before(before) || got.After(time.Now()) {
		t.Errorf("%v is not the current time", got)
	}
}

func TestFixed(t *testing.T) {
	at := time.Date(2026, 12, 8, 18, 20, 0, 123456789, time.UTC)
	if got := Fixed(at).Now(); !got.Equal(at.Truncate(time.Microsecond)) {
		t.Errorf("got %v", got)
	}
}
