package user

import "errors"

var (
	// ErrEmailTaken reports that the pool already has a user with the email
	// address, compared case-insensitively.
	ErrEmailTaken = errors.New("user: email address already registered")
	// ErrUsernameTaken reports that the pool already has a user with the
	// username, compared case-insensitively, or holds it for the one who left
	// it; see UsernamePolicy.Hold.
	ErrUsernameTaken = errors.New("user: username already taken")
	// ErrUsernameReserved reports a username that users cannot choose; see
	// UsernamePolicy.Reserved.
	ErrUsernameReserved = errors.New("user: username is reserved")
	// ErrPhoneTaken reports that the pool already has a user with the phone
	// number.
	ErrPhoneTaken = errors.New("user: phone number already registered")
	// ErrNotFound reports that no user matches.
	ErrNotFound = errors.New("user: not found")
	// ErrInvalidLinkToken reports an unknown, used or expired one-time token.
	ErrInvalidLinkToken = errors.New("user: invalid or expired token")
	// ErrWrongPassword reports that a signed-in user did not confirm an
	// action with their password.
	ErrWrongPassword = errors.New("user: wrong password")
	// ErrPasswordTemporary reports a sign-in with a password that the user
	// must first replace with their own, on ward's login page.
	ErrPasswordTemporary = errors.New("user: the password is temporary")
	// ErrLastAdmin reports a change that would leave nobody to administer
	// ward.
	ErrLastAdmin = errors.New("user: the last administrator")
	// ErrEmailUnverified reports an account that must prove its address
	// before it gains another way to sign in.
	ErrEmailUnverified = errors.New("user: email address not verified")
	// ErrPhoneUnverified reports an account that must prove its number before
	// it gains another way to sign in.
	ErrPhoneUnverified = errors.New("user: phone number not verified")
)
