package user

import (
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/pkg/token"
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

// Token is a one-time token mailed to a user. Only its digest is stored.
type Token struct {
	digest    token.Digest
	userID    uuid.UUID
	purpose   Purpose
	expiresAt time.Time
}

// IssueToken creates a token for the user and returns it with the plaintext
// to mail.
func IssueToken(userID uuid.UUID, purpose Purpose, now time.Time) (*Token, string) {
	plain, digest := token.New()
	return &Token{digest: digest, userID: userID, purpose: purpose, expiresAt: now.Add(purpose.Lifetime())}, plain
}

// RestoreToken rebuilds a stored token. Only repositories call it.
func RestoreToken(digest token.Digest, userID uuid.UUID, purpose Purpose, expiresAt time.Time) *Token {
	return &Token{digest: digest, userID: userID, purpose: purpose, expiresAt: expiresAt}
}

// Redeem checks that the token is still valid at now.
func (t *Token) Redeem(now time.Time) error {
	if !now.Before(t.expiresAt) {
		return ErrInvalidToken
	}
	return nil
}

func (t *Token) Digest() token.Digest { return t.digest }
func (t *Token) UserID() uuid.UUID    { return t.userID }
func (t *Token) Purpose() Purpose     { return t.purpose }
func (t *Token) ExpiresAt() time.Time { return t.expiresAt }
