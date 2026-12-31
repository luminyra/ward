package user

import (
	"slices"
	"strings"
	"time"

	"github.com/luminyra/veto"
)

// UsernamePolicy limits how the users of a pool choose their usernames. The
// zero UsernamePolicy limits nothing.
type UsernamePolicy struct {
	// ChangeInterval is the least time between a user's choice of a username
	// and their next.
	ChangeInterval time.Duration
	// Hold is how long a username stays unavailable to others once its owner
	// left it, so that nobody can pose as them. Repositories apply it, as they
	// do that no two users of a pool share a username.
	Hold time.Duration
	// Reserved are the usernames that users cannot choose, compared ignoring
	// case.
	Reserved []string
}

const (
	// MaxUsernamePeriod bounds the durations of a UsernamePolicy.
	MaxUsernamePeriod = 3650 * 24 * time.Hour
	// MaxReservedUsernames bounds its reserved names.
	MaxReservedUsernames = 1000
)

var periodRule = veto.NewRule("USERNAME_PERIOD", "must be whole seconds, from 0 to 3650 days", func(d time.Duration) bool {
	return d >= 0 && d <= MaxUsernamePeriod && d%time.Second == 0
})

// Validate reports every invalid field as a validation error.
func (p UsernamePolicy) Validate() error {
	return veto.All(
		veto.Field("change_interval", p.ChangeInterval, periodRule),
		veto.Field("hold", p.Hold, periodRule),
		veto.Field("reserved", p.Reserved, veto.MaxItems[string](MaxReservedUsernames)),
		veto.Each("reserved", p.Reserved, usernameRule),
	)
}

// Normalized returns p with its reserved names in lower case, sorted and
// without duplicates.
func (p UsernamePolicy) Normalized() UsernamePolicy {
	reserved := make([]string, len(p.Reserved))
	for i, name := range p.Reserved {
		reserved[i] = strings.ToLower(name)
	}
	slices.Sort(reserved)
	p.Reserved = slices.Compact(reserved)
	return p
}

// Reserves reports whether users cannot choose the username. p is Normalized.
func (p UsernamePolicy) Reserves(username Identifier) bool {
	_, found := slices.BinarySearch(p.Reserved, username.Key())
	return found
}

// UsernameChangedRecentlyError reports a user who has to wait before they
// change their username again.
type UsernameChangedRecentlyError struct {
	// Next is when they may.
	Next time.Time
}

func (e *UsernameChangedRecentlyError) Error() string {
	return "user: username changed recently, the next change is possible at " + e.Next.UTC().Format(time.RFC3339)
}
