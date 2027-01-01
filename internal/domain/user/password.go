package user

import (
	"cmp"
	"crypto/subtle"
	"strings"
	"unicode"

	"github.com/luminyra/veto"
)

// Password is a plaintext password that meets the policy. It exists only
// between the request and the hasher and is never stored.
type Password struct {
	plain string
}

const (
	// DefaultPasswordLength is the MinLength of a pool that set none.
	DefaultPasswordLength = 10
	// LeastPasswordLength and MostPasswordLength bound the MinLength of a
	// PasswordPolicy.
	LeastPasswordLength = 8
	MostPasswordLength  = 64
	// MaxPasswordLength is the most characters that any password has.
	MaxPasswordLength = 128
)

// PasswordPolicy is what the users of a pool must choose their passwords by.
// The zero PasswordPolicy has the defaults.
type PasswordPolicy struct {
	// MinLength is the least number of characters. It holds for passwords
	// about to be set, not for those that users have.
	MinLength int
	// AllowBreached takes passwords known from data breaches, which ward
	// otherwise refuses once it has an API to ask.
	AllowBreached bool
}

// Validate reports every invalid field as a validation error.
func (p PasswordPolicy) Validate() error {
	return veto.Field("min_length", p.Normalized().MinLength, veto.Between(LeastPasswordLength, MostPasswordLength))
}

// Normalized returns p with the defaults in place of zero fields.
func (p PasswordPolicy) Normalized() PasswordPolicy {
	p.MinLength = cmp.Or(p.MinLength, DefaultPasswordLength)
	return p
}

var maxPassword = veto.MaxRunes(MaxPasswordLength)

// NewPassword checks the policy: from its MinLength to 128 printable
// characters that differ from each of the account's identifiers, ignoring
// case.
func NewPassword(policy PasswordPolicy, plain string, identifiers ...Identifier) (Password, error) {
	err := veto.Field("password", plain, veto.MinRunes(policy.Normalized().MinLength), maxPassword, veto.Printable, func(value string) error {
		for _, id := range identifiers {
			if !id.IsZero() && sameText(value, id.value) {
				return veto.Fail("PASSWORD_EQUALS_IDENTIFIER", "must differ from what the account signs in with")
			}
		}
		return nil
	})
	if err != nil {
		return Password{}, err
	}
	return Password{plain: plain}, nil
}

// NotPassword rejects a new identifier that is the account's password,
// ignoring case: identifiers are shown to others.
func NotPassword(password string) veto.Rule[string] {
	return veto.NewRule("EQUALS_PASSWORD", "must differ from the password", func(value string) bool {
		return value == "" || !sameText(value, password)
	})
}

// sameText compares ignoring case, in constant time for equal lengths.
func sameText(a, b string) bool {
	return subtle.ConstantTimeCompare([]byte(fold(a)), []byte(fold(b))) == 1
}

// Plain returns the password for hashing.
func (p Password) Plain() string { return p.plain }

// fold maps each rune to the smallest rune of its case-folding orbit, so
// that comparisons ignore case in every script.
func fold(value string) string {
	return strings.Map(func(r rune) rune {
		first := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			first = min(first, next)
		}
		return first
	}, value)
}
