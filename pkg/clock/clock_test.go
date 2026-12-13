package clock

import (
	"testing"
	"time"
)

func TestClocks(t *testing.T) {
	if now := (System{}).Now(); now.Location() != time.UTC || time.Since(now) > time.Minute {
		t.Fatal("System is not the current UTC time")
	}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	if !Fixed(at).Now().Equal(at) {
		t.Fatal("Fixed moved")
	}
}
