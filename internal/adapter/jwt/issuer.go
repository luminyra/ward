// Package jwt issues ward's access tokens with seal.
package jwt

import (
	"context"
	"time"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/application/session/command"
	"github.com/luminyra/ward/pkg/clock"
)

// Issuer implements command.AccessTokenIssuer with RFC 9068 access tokens:
// typ at+jwt, the app ID as audience and the user ID as subject, plus sid,
// email and email_verified claims.
type Issuer struct {
	signer *seal.Signer
	ttl    time.Duration
	clock  clock.Clock
}

// NewIssuer signs with the ring's active key on behalf of issuer, the URL
// apps expect in iss.
func NewIssuer(issuer string, keys *seal.KeyRing, ttl time.Duration, clk clock.Clock) (*Issuer, error) {
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: keys, TTL: ttl, MaxTTL: ttl, Type: "at+jwt", Now: clk.Now})
	if err != nil {
		return nil, err
	}
	return &Issuer{signer: signer, ttl: ttl, clock: clk}, nil
}

func (i *Issuer) Issue(ctx context.Context, t command.AccessToken) (string, time.Time, error) {
	// Sign reads the clock again, so the reported expiry may come up to a
	// second before exp: clients refresh slightly early, never late.
	expiresAt := i.clock.Now().Truncate(time.Second).Add(i.ttl)
	signed, err := i.signer.Sign(ctx, seal.Token{
		Subject:  t.UserID.String(),
		Audience: []string{t.AppID.String()},
		Extra: map[string]any{
			"sid":            t.SessionID.String(),
			"email":          t.Email,
			"email_verified": t.EmailVerified,
		},
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return signed, expiresAt, nil
}
