package jwt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/clock"
)

// Verifier implements sessions.AccessTokenVerifier for the tokens an Issuer
// with the same issuer and keys signed.
type Verifier struct {
	issuer string
	keys   Keys
	clock  clock.Clock
	// access holds a *seal.Verifier of access tokens per audience, stored
	// only once a token of the audience verified, so that unverified
	// audiences cannot grow it.
	access sync.Map
}

// NewVerifier accepts the tokens of issuer signed with any of the keys.
func NewVerifier(issuer string, keys Keys, clk clock.Clock) *Verifier {
	return &Verifier{issuer: issuer, keys: keys, clock: clk}
}

func (v *Verifier) Verify(ctx context.Context, token string) (session.Identity, error) {
	// A token's audience is its app, which differs from token to token. It
	// is read first and then verified with the rest.
	audience, ok := unverifiedAudience(token)
	// The type RFC 9068 gives access tokens.
	if !ok || headerType(token) != "at+jwt" {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	if cached, ok := v.access.Load(audience); ok {
		return v.identity(ctx, token, audience, cached.(*seal.Verifier))
	}
	verifier, err := v.verifier(audience, v.keys.Access, 0)
	if err != nil {
		return session.Identity{}, err
	}
	who, err := v.identity(ctx, token, audience, verifier)
	if err == nil {
		v.access.Store(audience, verifier)
	}
	return who, err
}

// verifier returns a verifier of the tokens of the audience signed with the
// keys.
func (v *Verifier) verifier(audience string, keys *seal.KeyRing, leeway time.Duration) (*seal.Verifier, error) {
	return seal.NewVerifier(seal.VerifierConfig{
		Issuer: v.issuer, Audience: []string{audience}, Keys: keys, Now: v.clock.Now, Leeway: leeway,
	})
}

// identity verifies the token of the audience with verifier, and reads whom
// it is of.
func (v *Verifier) identity(ctx context.Context, token, audience string, verifier *seal.Verifier) (session.Identity, error) {
	claims, err := verifier.Verify(ctx, token)
	if errors.Is(err, seal.ErrUnauthenticated) {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	if err != nil {
		return session.Identity{}, err
	}
	var sessionID uuid.UUID
	appID, appErr := uuid.Parse(audience)
	userID, userErr := uuid.Parse(claims.Subject)
	if errors.Join(appErr, userErr, json.Unmarshal(claims.Raw["sid"], &sessionID)) != nil {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	var orgID uuid.UUID
	if raw, ok := claims.Raw["org_id"]; ok && json.Unmarshal(raw, &orgID) != nil {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	return session.Identity{AppID: appID, UserID: userID, SessionID: sessionID, OrgID: orgID}, nil
}

// Hint reads an ID token that ward signed, which may have expired up to
// lifetime ago, as an app sends to say whom it signed in. It fails with
// session.ErrInvalidAccessToken.
func (v *Verifier) Hint(ctx context.Context, token string, lifetime time.Duration) (session.Identity, error) {
	audience, ok := unverifiedAudience(token)
	if !ok {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	verifier, err := v.verifier(audience, v.keys.ID, lifetime)
	if err != nil {
		return session.Identity{}, err
	}
	return v.identity(ctx, token, audience, verifier)
}

// LogoutHint verifies an ID token at the earlier of now and its last
// valid instant. The token only selects a verification time. The issuer,
// audience, time claims and signature are still checked with our ID keys.
// Once expired, only the verified app may be used for confirmation.
func (v *Verifier) LogoutHint(ctx context.Context, token string) (session.Identity, error) {
	parts := strings.Split(token, ".")
	var times struct {
		Expiry int64 `json:"exp"`
	}
	if len(parts) != 3 {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil || json.Unmarshal(payload, &times) != nil || times.Expiry <= 0 {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	expires := time.Unix(times.Expiry, 0)
	if v.clock.Now().Before(expires) {
		return v.Hint(ctx, token, time.Nanosecond)
	}
	atExpiry := NewVerifier(v.issuer, v.keys, clock.Fixed(expires.Add(-time.Nanosecond)))
	who, err := atExpiry.Hint(ctx, token, time.Nanosecond)
	return session.Identity{AppID: who.AppID}, err
}

// headerType returns the typ of the token's header, which its signature
// covers.
func headerType(token string) string {
	encoded, _, _ := strings.Cut(token, ".")
	header, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil {
		return ""
	}
	var fields struct {
		Type string `json:"typ"`
	}
	if json.Unmarshal(header, &fields) != nil {
		return ""
	}
	return fields.Type
}

// unverifiedAudience returns the single audience that token claims.
func unverifiedAudience(token string) (string, bool) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return "", false
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", false
	}
	// A token with one audience carries it as a string or a list of one.
	var claims struct {
		Audience json.RawMessage `json:"aud"`
	}
	if json.Unmarshal(payload, &claims) != nil {
		return "", false
	}
	var one string
	if json.Unmarshal(claims.Audience, &one) == nil {
		return one, one != ""
	}
	var list []string
	if json.Unmarshal(claims.Audience, &list) != nil || len(list) != 1 {
		return "", false
	}
	return list[0], list[0] != ""
}
