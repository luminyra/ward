// Package jwt issues ward's access tokens with seal.
package jwt

import (
	"context"
	"time"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/pkg/clock"
)

// Issuer implements sessions.AccessTokenIssuer with RFC 9068 access tokens:
// typ at+jwt, the app ID as audience and the user ID as subject, plus sid;
// the claims OpenID Connect names for the identifiers the user has: email,
// email_verified, preferred_username, phone_number and
// phone_number_verified; and the device_id and platform of the session's
// device when its client told them.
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

func (i *Issuer) Issue(ctx context.Context, t sessions.AccessToken) (string, time.Time, error) {
	// Sign reads the clock again, so the reported expiry may come up to a
	// second before exp: clients refresh slightly early, never late.
	expiresAt := i.clock.Now().Truncate(time.Second).Add(i.ttl)
	extra := map[string]any{"sid": t.SessionID.String()}
	if t.Email != "" {
		extra["email"], extra["email_verified"] = t.Email, t.EmailVerified
	}
	if t.Username != "" {
		extra["preferred_username"] = t.Username
	}
	if t.Phone != "" {
		extra["phone_number"], extra["phone_number_verified"] = t.Phone, t.PhoneVerified
	}
	if t.DeviceID != "" {
		extra["device_id"] = t.DeviceID
	}
	if t.Platform != "" {
		extra["platform"] = string(t.Platform)
	}
	signed, err := i.signer.Sign(ctx, seal.Token{
		Subject:  t.UserID.String(),
		Audience: []string{t.AppID.String()},
		Extra:    extra,
	})
	if err != nil {
		return "", time.Time{}, err
	}
	return signed, expiresAt, nil
}
