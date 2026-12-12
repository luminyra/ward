// Package port declares what the session use cases need from outside.
package port

import (
	"context"
	"time"
	"uuid"
)

// PasswordHasher checks passwords against their stored encoding.
type PasswordHasher interface {
	Hash(ctx context.Context, password string) (string, error)
	// Verify reports whether password matches, and whether the encoding
	// uses outdated parameters and should be replaced.
	Verify(ctx context.Context, password, encoded string) (matched, rehash bool, err error)
}

// AccessToken lists the claims of an access token.
type AccessToken struct {
	AppID         uuid.UUID
	UserID        uuid.UUID
	SessionID     uuid.UUID
	Email         string
	EmailVerified bool
}

// AccessTokenIssuer signs access tokens.
type AccessTokenIssuer interface {
	// Issue returns the signed token and when it expires.
	Issue(ctx context.Context, t AccessToken) (string, time.Time, error)
}
