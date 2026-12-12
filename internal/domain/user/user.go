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

// Register creates an active user whose email address is not yet verified.
// passwordHash is the hasher's encoding of a valid Password.
func Register(id, appID uuid.UUID, email Email, displayName, passwordHash string, now time.Time) (*User, error) {
	displayName = strings.TrimSpace(displayName)
	if err := veto.Field("display_name", displayName, veto.MaxRunes(100), veto.Printable); err != nil {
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

func (u *User) ID() uuid.UUID               { return u.id }
func (u *User) AppID() uuid.UUID            { return u.appID }
func (u *User) Email() Email                { return u.email }
func (u *User) DisplayName() string         { return u.displayName }
func (u *User) PasswordHash() string        { return u.passwordHash }
func (u *User) Status() Status              { return u.status }
func (u *User) EmailVerifiedAt() *time.Time { return u.emailVerifiedAt }
func (u *User) CreatedAt() time.Time        { return u.createdAt }
