package app

import "errors"

var (
	// ErrNotFound reports that no app matches.
	ErrNotFound = errors.New("app: not found")
	// ErrSecretKeyNotFound reports that the app has no such key.
	ErrSecretKeyNotFound = errors.New("app: secret key not found")
	// ErrWebhookNotFound reports that the app has no such webhook.
	ErrWebhookNotFound = errors.New("app: webhook not found")
	// ErrTooManyWebhooks reports an app with as many webhooks as it may
	// have.
	ErrTooManyWebhooks = errors.New("app: too many webhooks")
	// ErrMalformedSecretKey reports a string that is not a secret key.
	ErrMalformedSecretKey = errors.New("app: malformed secret key")
	// ErrNoEmailChange reports that the app has no page to confirm a new
	// address on, so its users cannot change theirs.
	ErrNoEmailChange = errors.New("app: changing email addresses is off")
	// ErrConsole reports an attempt to delete the app that administrators
	// sign in to.
	ErrConsole = errors.New("app: the console's app stays")
	// ErrMethodDisabled reports a way of signing in that the app's users may
	// not use.
	ErrMethodDisabled = errors.New("app: this way of signing in is off")
)
