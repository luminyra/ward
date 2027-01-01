package user

import (
	"context"
	"crypto/rand"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/veto"
)

// UsernamePolicy limits how the users of a pool choose their usernames, and
// says whether ward gives one to those who have none. The zero UsernamePolicy
// limits and gives nothing.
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
	// GivenPrefix is what the username starts with that an account gets which
	// is made without one. Empty gives none.
	GivenPrefix string
}

const (
	// MaxUsernamePeriod bounds the durations of a UsernamePolicy.
	MaxUsernamePeriod = 3650 * 24 * time.Hour
	// MaxReservedUsernames bounds its reserved names.
	MaxReservedUsernames = 1000
	// givenLength is how many random characters follow a GivenPrefix.
	givenLength = 8
)

var givenPrefixPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{0,15}$`)

var givenPrefixRule = veto.NewRule("USERNAME_PREFIX", "must be at most 16 letters, digits, dots, hyphens or underscores, starting with a letter",
	func(s string) bool { return s == "" || givenPrefixPattern.MatchString(s) })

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
		veto.Field("given_prefix", p.GivenPrefix, givenPrefixRule),
	)
}

// Normalized returns p in lower case, with its reserved names sorted and
// without duplicates.
func (p UsernamePolicy) Normalized() UsernamePolicy {
	reserved := make([]string, len(p.Reserved))
	for i, name := range p.Reserved {
		reserved[i] = strings.ToLower(name)
	}
	slices.Sort(reserved)
	p.Reserved, p.GivenPrefix = slices.Compact(reserved), strings.ToLower(p.GivenPrefix)
	return p
}

// Reserves reports whether users cannot choose the username. p is Normalized.
func (p UsernamePolicy) Reserves(username Identifier) bool {
	_, found := slices.BinarySearch(p.Reserved, username.Key())
	return found
}

// MakeUp returns a username of the GivenPrefix and random letters and digits,
// which may be taken or reserved.
func (p UsernamePolicy) MakeUp() (Identifier, error) {
	return ParseUsername(p.GivenPrefix + strings.ToLower(rand.Text()[:givenLength]))
}

// GiveUsername gives u, unless they have a username, one that the policy of
// their pool makes up and that nobody in users has. The user may change it at
// any time. Without a GivenPrefix it does nothing. The caller stores u, which
// still fails with ErrUsernameTaken in the unlikely case that another user
// gets the same one at this moment, or that it is held.
func GiveUsername(ctx context.Context, users Repository, u *User, p UsernamePolicy) error {
	if p.GivenPrefix == "" || u.Username() != "" {
		return nil
	}
	for range 5 {
		name, err := p.MakeUp()
		if err != nil {
			return err
		}
		if p.Reserves(name) {
			continue
		}
		_, err = users.Find(ctx, u.PoolID(), name)
		if errors.Is(err, ErrNotFound) {
			u.claim(Claim{Identifier: name})
			return nil
		}
		if err != nil {
			return err
		}
	}
	return ErrUsernameTaken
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
