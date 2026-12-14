package timing

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"
)

func TestFloor(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		start := time.Now()
		wait := Floor(time.Second)
		time.Sleep(400 * time.Millisecond)
		if err := wait(t.Context()); err != nil || time.Since(start) != time.Second {
			t.Fatalf("waited %v, %v", time.Since(start), err)
		}
		gone, cancel := context.WithCancel(t.Context())
		cancel()
		if err := Floor(time.Second)(gone); !errors.Is(err, context.Canceled) {
			t.Fatalf("got %v", err)
		}
	})
}
