// Package clock lets code read the time through an interface, so that tests
// can fix it.
package clock

import "time"

// Clock tells the current time.
type Clock interface {
	Now() time.Time
}

// System reads the system clock in UTC.
type System struct{}

// Now returns the current time in UTC.
func (System) Now() time.Time { return time.Now().UTC() }

// Fixed always returns t.
type Fixed time.Time

// Now returns the fixed time.
func (f Fixed) Now() time.Time { return time.Time(f) }
