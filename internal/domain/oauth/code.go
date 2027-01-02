// Package oauth is what ward keeps of the OAuth 2.1 authorization code flow:
// the codes that a browser carries from ward's login page to an app, which
// trades them for tokens.
package oauth

import (
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/seal"
)

// CodeLifetime is how long a code waits to be traded for tokens.
const CodeLifetime = time.Minute

var (
	// ErrInvalidGrant reports a code that is unknown, expired or not the
	// caller's, or a verifier that does not match it.
	ErrInvalidGrant = errors.New("oauth: invalid grant")
	// ErrCodeReused reports a code that was traded before, which means
	// someone else holds it: what it was traded for must end.
	ErrCodeReused = errors.New("oauth: code used already")
)

// The scopes ward knows. Others are ignored.
const (
	ScopeOpenID        = "openid"
	ScopeProfile       = "profile"
	ScopeEmail         = "email"
	ScopePhone         = "phone"
	ScopeOfflineAccess = "offline_access"
)

// Scopes are the ones ward knows.
var Scopes = []string{ScopeOpenID, ScopeProfile, ScopeEmail, ScopePhone, ScopeOfflineAccess}

// ParseScopes returns the scopes of a space-separated list that ward knows.
func ParseScopes(list string) []string {
	var found []string
	for scope := range strings.FieldsSeq(list) {
		if slices.Contains(Scopes, scope) && !slices.Contains(found, scope) {
			found = append(found, scope)
		}
	}
	return found
}

// Grant is what a signed-in user let an app have.
type Grant struct {
	AppID  uuid.UUID
	UserID uuid.UUID
	// SignOnID is the sign-on at ward that granted it.
	SignOnID uuid.UUID
	// RedirectURI is where the code was sent, and Challenge the S256 PKCE
	// challenge of who asked.
	RedirectURI string
	Challenge   string
	Nonce       string
	Scopes      []string
	// ClientID is the registered client that asked and Resource what it asked
	// for, or both zero when the app itself did.
	ClientID uuid.UUID
	Resource string
	// OrganizationID is the one that the session is to speak for, or zero.
	OrganizationID uuid.UUID
	// AuthTime is when the user last proved who they are.
	AuthTime time.Time
}

// Code is a grant on its way to an app, kept by the digest of the code.
type Code struct {
	Digest [sha256.Size]byte
	Grant
	ExpiresAt time.Time
	// Used marks a code that was traded. SessionID is that of the session it
	// is traded for, reserved before the session starts, and zero again once a
	// second use has called it off.
	Used      bool
	SessionID uuid.UUID
}

// NewCode returns a code for the grant, and the code itself, which is not
// kept.
func NewCode(g Grant, now time.Time) (*Code, string) {
	plain, digest := seal.GenerateOpaqueToken()
	return &Code{Digest: digest, Grant: g, ExpiresAt: now.Add(CodeLifetime)}, plain
}

// Redeem trades the code, once, for the app that shows the redirect URI it
// was sent to and the verifier of its challenge. It fails with
// ErrInvalidGrant, and with ErrCodeReused for a code traded before.
func (c *Code) Redeem(appID uuid.UUID, redirectURI, verifier string, now time.Time) error {
	if c.AppID != appID || c.RedirectURI != redirectURI || !VerifierMatches(c.Challenge, verifier) {
		return ErrInvalidGrant
	}
	if c.Used {
		return ErrCodeReused
	}
	if !now.Before(c.ExpiresAt) {
		return ErrInvalidGrant
	}
	c.Used = true
	return nil
}

// IssuedTo checks that the code was sent to the registered client, or to an app
// itself for the zero ID, failing with ErrInvalidGrant, and that it is for the
// resource, failing with ErrInvalidTarget, unless that is "".
func (c *Code) IssuedTo(clientID uuid.UUID, resource string) error {
	if c.ClientID != clientID {
		return ErrInvalidGrant
	}
	if resource != "" && c.Resource != resource {
		return ErrInvalidTarget
	}
	return nil
}

// ValidChallenge reports whether s can be an S256 code challenge: a SHA-256
// in unpadded base64url.
func ValidChallenge(s string) bool {
	digest, err := base64.RawURLEncoding.DecodeString(s)
	return err == nil && len(digest) == sha256.Size
}

// VerifierMatches reports whether verifier is the code verifier of the S256
// challenge (RFC 7636).
func VerifierMatches(challenge, verifier string) bool {
	const unreserved = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-._~"
	if len(verifier) < 43 || len(verifier) > 128 || strings.Trim(verifier, unreserved) != "" {
		return false
	}
	digest := sha256.Sum256([]byte(verifier))
	return subtle.ConstantTimeCompare([]byte(base64.RawURLEncoding.EncodeToString(digest[:])), []byte(challenge)) == 1
}

// Repository stores codes.
type Repository interface {
	Add(ctx context.Context, c *Code) error
	// Redeem loads the code of the digest, applies fn and saves Used and
	// SessionID when fn succeeds. Redemptions of one code apply one after
	// another. It returns ErrInvalidGrant for an unknown code, and fn's error.
	Redeem(ctx context.Context, digest [sha256.Size]byte, fn func(*Code) error) error
	// SessionOf returns the SessionID of the code, or ErrInvalidGrant.
	SessionOf(ctx context.Context, digest [sha256.Size]byte) (uuid.UUID, error)
}
