// Package timing hides how long work took behind a least duration, so that
// a response's timing does not tell which way it went.
package timing

import (
	"context"
	"time"
)

// Floor starts counting d and returns a wait for the rest of it, which
// fails with the context's error if that ends first.
func Floor(d time.Duration) func(context.Context) error {
	passed := time.After(d)
	return func(ctx context.Context) error {
		select {
		case <-passed:
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}
