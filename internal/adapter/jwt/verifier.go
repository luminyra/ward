package jwt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"strings"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/clock"
)

// Verifier implements sessions.AccessTokenVerifier for the tokens an Issuer
// with the same issuer and keys signed.
type Verifier struct {
	issuer string
	keys   *seal.KeyRing
	clock  clock.Clock
}

// NewVerifier accepts the tokens of issuer signed with any key of the ring.
func NewVerifier(issuer string, keys *seal.KeyRing, clk clock.Clock) *Verifier {
	return &Verifier{issuer: issuer, keys: keys, clock: clk}
}

func (v *Verifier) Verify(ctx context.Context, token string) (session.Identity, error) {
	// A token's audience is its app, which differs from token to token. It
	// is read first and then verified with the rest.
	audience, ok := unverifiedAudience(token)
	if !ok {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	verifier, err := seal.NewVerifier(seal.VerifierConfig{
		Issuer: v.issuer, Audience: []string{audience}, Keys: v.keys, Now: v.clock.Now,
	})
	if err != nil {
		return session.Identity{}, err
	}
	claims, err := verifier.Verify(ctx, token)
	if errors.Is(err, seal.ErrUnauthenticated) {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	if err != nil {
		return session.Identity{}, err
	}
	var sid string
	appID, appErr := uuid.Parse(audience)
	userID, userErr := uuid.Parse(claims.Subject)
	sidErr := json.Unmarshal(claims.Raw["sid"], &sid)
	sessionID, parseErr := uuid.Parse(sid)
	if errors.Join(appErr, userErr, sidErr, parseErr) != nil {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	return session.Identity{AppID: appID, UserID: userID, SessionID: sessionID}, nil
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
