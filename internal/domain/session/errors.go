package session

import (
	"errors"
	"fmt"
	"time"
)

var (
	// ErrInvalidToken reports a refresh token that is unknown, expired,
	// already used, or belongs to an ended session or to another app.
	ErrInvalidToken = errors.New("session: invalid refresh token")
	// ErrClientRequired refuses to refresh a confidential session without
	// the app's secret key.
	ErrClientRequired = errors.New("session: the app must authenticate to refresh")
	// ErrTokenReused is the ErrInvalidToken of a token that was replaced
	// and came back, which ends its session.
	ErrTokenReused = fmt.Errorf("%w: reused", ErrInvalidToken)
	// ErrInvalidCredentials reports a failed sign-in. It does not say
	// whether the address, the password or the account was at fault, unless
	// it is a *DisabledError.
	ErrInvalidCredentials = errors.New("session: invalid credentials")
	// ErrInvalidAccessToken reports an access token that is not ward's, has
	// expired, or belongs to a session or account that may not be used.
	ErrInvalidAccessToken = errors.New("session: invalid access token")
	// ErrNotFound reports that there is no such session, or, to one who would
	// end it, no such open session of theirs.
	ErrNotFound = errors.New("session: not found")
	// ErrSignInRejected reports a sign-in that the app's login policy
	// refuses, because the user has a session on the same platform.
	ErrSignInRejected = errors.New("session: sign-in rejected: signed in on another device of the platform")
	// ErrReauthenticate reports that what was asked takes a more recent
	// sign-in than the session's.
	ErrReauthenticate = errors.New("session: sign in again")
)

// DisabledError reports a sign-in to a disabled account by someone who proved
// that it is theirs. It is an ErrInvalidCredentials.
type DisabledError struct {
	// Until is when the user is to be enabled again, or zero.
	Until time.Time
}

func (*DisabledError) Error() string { return "session: the account is disabled" }

func (*DisabledError) Unwrap() error { return ErrInvalidCredentials }
