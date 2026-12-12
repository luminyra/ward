package app

import "errors"

var (
	// ErrNotFound reports that no app matches.
	ErrNotFound = errors.New("app: not found")
	// ErrSecretKeyNotFound reports that the app has no such key.
	ErrSecretKeyNotFound = errors.New("app: secret key not found")
	// ErrMalformedSecretKey reports a string that is not a secret key.
	ErrMalformedSecretKey = errors.New("app: malformed secret key")
)
