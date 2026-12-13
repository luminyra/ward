package session

import "errors"

var (
	// ErrInvalidToken reports a refresh token that is unknown, expired,
	// already used, or belongs to an ended session or to another app.
	ErrInvalidToken = errors.New("session: invalid refresh token")
	// ErrInvalidCredentials reports a failed sign-in. It does not say
	// whether the address, the password or the account was at fault.
	ErrInvalidCredentials = errors.New("session: invalid credentials")
)
