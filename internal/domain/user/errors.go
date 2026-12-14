package user

import "errors"

var (
	// ErrEmailTaken reports that the app already has a user with the email
	// address, compared case-insensitively.
	ErrEmailTaken = errors.New("user: email address already registered")
	// ErrNotFound reports that no user matches.
	ErrNotFound = errors.New("user: not found")
	// ErrInvalidLinkToken reports an unknown, used or expired one-time token.
	ErrInvalidLinkToken = errors.New("user: invalid or expired token")
	// ErrWrongPassword reports that a signed-in user did not confirm an
	// action with their password.
	ErrWrongPassword = errors.New("user: wrong password")
)
