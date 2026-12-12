package ratelimit

import (
	"testing"
	"time"
)

func TestKeyed(t *testing.T) {
	k, err := New(Policy{Rate: 1, Per: time.Hour, Burst: 2}, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !k.Allow("a") || !k.Allow("a") || k.Allow("a") {
		t.Fatal("key a was not limited to its burst")
	}
	if !k.Allow("b") {
		t.Fatal("key b shared key a's bucket")
	}
	if _, err := New(Policy{Rate: 0}, 10); err == nil {
		t.Fatal("a zero rate was accepted")
	}
	if _, err := New(Policy{Rate: 1}, 0); err == nil {
		t.Fatal("a zero capacity was accepted")
	}
}
