// Package jwt issues ward's access tokens with seal.
package jwt

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/pkg/clock"
)

// Issuer implements sessions.AccessTokenIssuer with RFC 9068 access tokens:
// typ at+jwt, the app ID as audience and the user ID as subject, plus sid;
// the claims OpenID Connect names for the identifiers the user has: email,
// email_verified, preferred_username, phone_number and
// phone_number_verified; the device_id and platform of the session's device
// when its client told them; the user's roles in the app; and org_id and
// org_roles of the organization the session speaks for. It also signs the ID tokens of OpenID
// Connect, typ JWT and with keys of their own, which live as long.
type Issuer struct {
	signer *seal.Signer
	ids    *seal.Signer
	ttl    time.Duration
	clock  clock.Clock
}

// NewIssuer signs with the active keys on behalf of issuer, the URL apps
// expect in iss.
func NewIssuer(issuer string, keys Keys, ttl time.Duration, clk clock.Clock) (*Issuer, error) {
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: keys.Access, TTL: ttl, MaxTTL: ttl, Type: "at+jwt", Now: clk.Now})
	if err != nil {
		return nil, err
	}
	ids, err := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: keys.ID, TTL: ttl, MaxTTL: ttl, Now: clk.Now})
	if err != nil {
		return nil, err
	}
	return &Issuer{signer: signer, ids: ids, ttl: ttl, clock: clk}, nil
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
	if len(t.Roles) > 0 {
		extra["roles"] = t.Roles
	}
	if t.OrgID != (uuid.UUID{}) {
		// A member without roles says so, rather than nothing.
		extra["org_id"], extra["org_roles"] = t.OrgID.String(), append([]string{}, t.OrgRoles...)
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

// IssueID signs an ID token.
func (i *Issuer) IssueID(ctx context.Context, t sessions.IDToken) (string, error) {
	extra := map[string]any{"sid": t.SessionID.String(), "auth_time": t.AuthTime.Unix()}
	for claim, value := range map[string]string{
		"nonce": t.Nonce, "name": t.DisplayName, "preferred_username": t.Username, "picture": t.Picture,
	} {
		if value != "" {
			extra[claim] = value
		}
	}
	if t.Email != "" {
		extra["email"], extra["email_verified"] = t.Email, t.EmailVerified
	}
	if t.Phone != "" {
		extra["phone_number"], extra["phone_number_verified"] = t.Phone, t.PhoneVerified
	}
	if len(t.Roles) > 0 {
		extra["roles"] = t.Roles
	}
	return i.ids.Sign(ctx, seal.Token{Subject: t.UserID.String(), Audience: []string{t.AppID.String()}, Extra: extra})
}
