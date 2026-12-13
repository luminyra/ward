package user

import (
	"strings"

	"github.com/luminyra/veto"
)

// Email is a syntactically valid address. Users compare addresses
// case-insensitively but keep the spelling the user registered with.
type Email struct {
	address string
}

// ParseEmail trims s and checks that it is an email address.
func ParseEmail(s string) (Email, error) {
	s = strings.TrimSpace(s)
	if err := veto.Field("email", s, veto.Required, veto.Email); err != nil {
		return Email{}, err
	}
	return Email{address: s}, nil
}

func (e Email) String() string { return e.address }

// RestoreEmail rebuilds a stored address without validating it. Only
// repositories call it.
func RestoreEmail(s string) Email { return Email{address: s} }
