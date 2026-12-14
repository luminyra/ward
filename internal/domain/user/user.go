package user

import (
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/veto"
)

// Status says whether a user may sign in.
type Status string

const (
	Active   Status = "active"
	Disabled Status = "disabled"
)

// User is the aggregate root.
type User struct {
	id              uuid.UUID
	appID           uuid.UUID
	email           Email
	displayName     string
	passwordHash    string
	status          Status
	emailVerifiedAt *time.Time
	createdAt       time.Time
}

// ParseID parses a user ID. A malformed one names no user.
func ParseID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.UUID{}, ErrNotFound
	}
	return id, nil
}

// Register creates an active user whose email address is not yet verified.
// passwordHash is the hasher's encoding of a valid Password.
func Register(id, appID uuid.UUID, email Email, displayName, passwordHash string, now time.Time) (*User, error) {
	displayName, err := parseDisplayName(displayName)
	if err != nil {
		return nil, err
	}
	if passwordHash == "" {
		return nil, errors.New("user: missing password hash")
	}
	return &User{
		id: id, appID: appID, email: email, displayName: displayName,
		passwordHash: passwordHash, status: Active, createdAt: now,
	}, nil
}

// Import creates an active user brought from elsewhere. passwordHash is
// empty for a user without a password, who sets one by resetting it, and
// verified says the address is known to be the user's.
func Import(id, appID uuid.UUID, email Email, displayName, passwordHash string, verified bool, now time.Time) (*User, error) {
	displayName, err := parseDisplayName(displayName)
	if err != nil {
		return nil, err
	}
	u := &User{
		id: id, appID: appID, email: email, displayName: displayName,
		passwordHash: passwordHash, status: Active, createdAt: now,
	}
	if verified {
		u.VerifyEmail(now)
	}
	return u, nil
}

func parseDisplayName(s string) (string, error) {
	s = strings.TrimSpace(s)
	return s, veto.Field("display_name", s, veto.MaxRunes(100), veto.Printable)
}

// Restore rebuilds a stored user without validating it. Only repositories
// call it.
func Restore(id, appID uuid.UUID, email Email, displayName, passwordHash string, status Status, emailVerifiedAt *time.Time, createdAt time.Time) *User {
	return &User{
		id: id, appID: appID, email: email, displayName: displayName, passwordHash: passwordHash,
		status: status, emailVerifiedAt: emailVerifiedAt, createdAt: createdAt,
	}
}

// CanSignIn reports whether the user may start a session.
func (u *User) CanSignIn() bool { return u.status == Active }

// EmailVerified reports whether the user proved they own the address.
func (u *User) EmailVerified() bool { return u.emailVerifiedAt != nil }

// VerifyEmail records that the user proved they own the address. The first
// verification time is kept.
func (u *User) VerifyEmail(now time.Time) {
	if u.emailVerifiedAt == nil {
		u.emailVerifiedAt = &now
	}
}

// ChangePassword replaces the password. passwordHash is the hasher's
// encoding of a valid Password.
func (u *User) ChangePassword(passwordHash string) error {
	if passwordHash == "" {
		return errors.New("user: missing password hash")
	}
	u.passwordHash = passwordHash
	return nil
}

// Rename sets the name the user goes by, which may be empty.
func (u *User) Rename(displayName string) error {
	name, err := parseDisplayName(displayName)
	if err != nil {
		return err
	}
	u.displayName = name
	return nil
}

// ChangeEmail moves the account to an address the user proved they own.
func (u *User) ChangeEmail(email Email, now time.Time) {
	u.email, u.emailVerifiedAt = email, &now
}

// Disable stops the user signing in.
func (u *User) Disable() { u.status = Disabled }

// Enable lets a disabled user sign in again.
func (u *User) Enable() { u.status = Active }

func (u *User) ID() uuid.UUID               { return u.id }
func (u *User) AppID() uuid.UUID            { return u.appID }
func (u *User) Email() Email                { return u.email }
func (u *User) DisplayName() string         { return u.displayName }
func (u *User) PasswordHash() string        { return u.passwordHash }
func (u *User) Status() Status              { return u.status }
func (u *User) EmailVerifiedAt() *time.Time { return u.emailVerifiedAt }
func (u *User) CreatedAt() time.Time        { return u.createdAt }
