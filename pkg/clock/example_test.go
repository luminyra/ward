package clock_test

import (
	"fmt"
	"time"

	"github.com/luminyra/ward/pkg/clock"
)

// ExampleFixed uses a fixed time, so that tests see the same instant.
func ExampleFixed() {
	now := clock.Fixed(time.Date(2026, time.December, 14, 9, 0, 0, 0, time.UTC))
	fmt.Println(now.Now().Format(time.DateOnly))
	// Output: 2026-12-14
}
