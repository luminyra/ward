package session

import "errors"

var (
	// ErrInvalidToken reports a refresh token that is unknown, expired,
	// already used, or belongs to an ended session or to another app.
	ErrInvalidToken = errors.New("session: invalid refresh token")
	// ErrInvalidCredentials reports a failed sign-in. It does not say
	// whether the address, the password or the account was at fault.
	ErrInvalidCredentials = errors.New("session: invalid credentials")
	// ErrInvalidAccessToken reports an access token that is not ward's, has
	// expired, or belongs to a session or account that may not be used.
	ErrInvalidAccessToken = errors.New("session: invalid access token")
	// ErrNotFound reports that the user has no such open session.
	ErrNotFound = errors.New("session: not found")
)
