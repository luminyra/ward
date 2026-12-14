package user

import (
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

var (
	minPassword = veto.MinRunes(12)
	maxPassword = veto.MaxRunes(128)
)

// NewPassword checks the policy: 12 to 128 printable characters that differ
// from each of the account's identifiers, ignoring case.
func NewPassword(plain string, identifiers ...Identifier) (Password, error) {
	err := veto.Field("password", plain, minPassword, maxPassword, veto.Printable, func(value string) error {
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
