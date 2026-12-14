package user

import (
	"errors"
	"regexp"
	"slices"
	"strings"

	"github.com/luminyra/veto"
)

// Kind is a kind of identifier. A user has at most one of each.
type Kind string

const (
	EmailKind    Kind = "email"
	UsernameKind Kind = "username"
	PhoneKind    Kind = "phone"
)

// Kinds lists every Kind, the one an account is best known by first.
var Kinds = []Kind{EmailKind, UsernameKind, PhoneKind}

// Identifier is what names an account, such as an email address, and what a
// user types to sign in. Two users of a pool never share one. The zero
// Identifier names nothing.
type Identifier struct {
	kind  Kind
	value string
}

// The patterns keep the kinds apart: only an address holds an @, only a
// phone number starts with +, and a username starts with a letter.
var (
	usernamePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_.-]{2,31}$`)
	phonePattern    = regexp.MustCompile(`^\+[1-9][0-9]{6,14}$`)
)

var (
	usernameRule = veto.NewRule("USERNAME", "must be 3 to 32 letters, digits, dots, hyphens or underscores, starting with a letter", usernamePattern.MatchString)
	phoneRule    = veto.NewRule("PHONE", "must be a phone number with its country code, such as +8613800138000", phonePattern.MatchString)
)

// ParseUsername trims s and checks that it is a username. Its violations
// name the field username.
func ParseUsername(s string) (Identifier, error) {
	return parse(UsernameKind, strings.TrimSpace(s), usernameRule)
}

// ParsePhone trims s and checks that it is a phone number in the E.164
// form. Its violations name the field phone.
func ParsePhone(s string) (Identifier, error) {
	return parse(PhoneKind, strings.TrimSpace(s), phoneRule)
}

func parse(kind Kind, value string, rule veto.Rule[string]) (Identifier, error) {
	if err := veto.Field(string(kind), value, veto.Required, rule); err != nil {
		return Identifier{}, err
	}
	return Identifier{kind: kind, value: value}, nil
}

// ParseIdentifier reads what a user typed to name their account, telling its
// kind by its form. Its violations name the field identifier.
func ParseIdentifier(s string) (Identifier, error) {
	s = strings.TrimSpace(s)
	var (
		id  Identifier
		err error
	)
	switch {
	case strings.Contains(s, "@"):
		var email Email
		email, err = ParseEmail(s)
		id = email.Identifier()
	case strings.HasPrefix(s, "+"):
		id, err = ParsePhone(s)
	default:
		id, err = ParseUsername(s)
	}
	if s == "" {
		err = veto.Field("identifier", s, veto.Required)
	}
	if err != nil {
		if invalid, ok := errors.AsType[*veto.Error](err); ok {
			for i := range invalid.Violations {
				invalid.Violations[i].Field = "identifier"
			}
		}
		return Identifier{}, err
	}
	return id, nil
}

// RestoreIdentifier rebuilds a stored identifier without validating it.
// Only repositories call it.
func RestoreIdentifier(kind Kind, value string) Identifier {
	return Identifier{kind: kind, value: value}
}

func (i Identifier) Kind() Kind     { return i.kind }
func (i Identifier) String() string { return i.value }
func (i Identifier) IsZero() bool   { return i == Identifier{} }

// Key is the value as identifiers are compared: ignoring case.
func (i Identifier) Key() string { return strings.ToLower(i.value) }

// SignUpKinds lists the kinds an account may be signed up with. A number
// takes proof that it is the user's: an account is made for one by signing
// in with a code texted to it.
var SignUpKinds = []Kind{EmailKind, UsernameKind, PhoneKind}

// ValidateKinds checks the kinds an app signs accounts up with: it reports an
// empty list, a kind not in SignUpKinds and a repeated one.
func ValidateKinds(kinds []Kind) error {
	return veto.All(
		veto.Field("identifiers", kinds, veto.MinItems[Kind](1), veto.MaxItems[Kind](len(SignUpKinds))),
		veto.Each("identifiers", kinds, veto.OneOf(SignUpKinds...)),
		veto.Field("identifiers", kinds, veto.NewRule("DUPLICATE_KIND", "must not repeat a kind", func(k []Kind) bool {
			return len(slices.Compact(slices.Sorted(slices.Values(k)))) == len(k)
		})),
	)
}
