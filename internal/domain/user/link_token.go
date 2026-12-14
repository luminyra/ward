package user

import (
	"crypto/sha256"
	"time"
	"uuid"

	"github.com/luminyra/seal"
)

// Purpose says what a one-time token allows.
type Purpose string

const (
	VerifyEmail   Purpose = "verify_email"
	ResetPassword Purpose = "reset_password"
	ChangeEmail   Purpose = "change_email"
)

// Lifetime returns how long a token for the purpose stays valid. A reset
// token grants control of the account, so it lives briefly.
func (p Purpose) Lifetime() time.Duration {
	if p == ResetPassword {
		return time.Hour
	}
	return 24 * time.Hour
}

// LinkToken is a one-time token mailed to a user inside a link. Only its
// digest is stored.
type LinkToken struct {
	digest    [sha256.Size]byte
	userID    uuid.UUID
	purpose   Purpose
	expiresAt time.Time
	// newEmail is the address a ChangeEmail token moves the account to,
	// and the zero Email for other purposes.
	newEmail Email
}

// IssueLinkToken creates a token for the user and returns it with the
// plaintext to mail.
func IssueLinkToken(userID uuid.UUID, purpose Purpose, now time.Time) (*LinkToken, string) {
	plain, digest := seal.GenerateOpaqueToken()
	return &LinkToken{digest: digest, userID: userID, purpose: purpose, expiresAt: now.Add(purpose.Lifetime())}, plain
}

// IssueEmailChangeToken creates the token that moves the user to newEmail
// and returns it with the plaintext to mail there.
func IssueEmailChangeToken(userID uuid.UUID, newEmail Email, now time.Time) (*LinkToken, string) {
	t, plain := IssueLinkToken(userID, ChangeEmail, now)
	t.newEmail = newEmail
	return t, plain
}

// RestoreLinkToken rebuilds a stored token. Only repositories call it.
func RestoreLinkToken(digest [sha256.Size]byte, userID uuid.UUID, purpose Purpose, expiresAt time.Time, newEmail Email) *LinkToken {
	return &LinkToken{digest: digest, userID: userID, purpose: purpose, expiresAt: expiresAt, newEmail: newEmail}
}

// Redeem checks that the token is still valid at now.
func (t *LinkToken) Redeem(now time.Time) error {
	if !now.Before(t.expiresAt) {
		return ErrInvalidLinkToken
	}
	return nil
}

func (t *LinkToken) NewEmail() Email           { return t.newEmail }
func (t *LinkToken) Digest() [sha256.Size]byte { return t.digest }
func (t *LinkToken) UserID() uuid.UUID         { return t.userID }
func (t *LinkToken) Purpose() Purpose          { return t.purpose }
func (t *LinkToken) ExpiresAt() time.Time      { return t.expiresAt }
