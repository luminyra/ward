package user

import (
	"time"
	"uuid"

	"github.com/luminyra/ward/pkg/token"
)

// Purpose says what a one-time token allows.
type Purpose string

const (
	VerifyEmail   Purpose = "verify_email"
	ResetPassword Purpose = "reset_password"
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
	digest    token.Digest
	userID    uuid.UUID
	purpose   Purpose
	expiresAt time.Time
}

// IssueLinkToken creates a token for the user and returns it with the
// plaintext to mail.
func IssueLinkToken(userID uuid.UUID, purpose Purpose, now time.Time) (*LinkToken, string) {
	plain, digest := token.New()
	return &LinkToken{digest: digest, userID: userID, purpose: purpose, expiresAt: now.Add(purpose.Lifetime())}, plain
}

// RestoreLinkToken rebuilds a stored token. Only repositories call it.
func RestoreLinkToken(digest token.Digest, userID uuid.UUID, purpose Purpose, expiresAt time.Time) *LinkToken {
	return &LinkToken{digest: digest, userID: userID, purpose: purpose, expiresAt: expiresAt}
}

// Redeem checks that the token is still valid at now.
func (t *LinkToken) Redeem(now time.Time) error {
	if !now.Before(t.expiresAt) {
		return ErrInvalidLinkToken
	}
	return nil
}

func (t *LinkToken) Digest() token.Digest { return t.digest }
func (t *LinkToken) UserID() uuid.UUID    { return t.userID }
func (t *LinkToken) Purpose() Purpose     { return t.purpose }
func (t *LinkToken) ExpiresAt() time.Time { return t.expiresAt }
