package jwt

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/application/machines"
	"github.com/luminyra/ward/internal/domain/machine"
	"github.com/luminyra/ward/pkg/clock"
)

// The claims that tell a machine's access token from a user's, besides its
// sub, which is machine_ and a UUID.
const (
	// ClaimPrincipal is "machine" in a machine's token, and absent in a
	// user's.
	ClaimPrincipal = "principal_type"
	// ClaimMachineKind is the machine's kind, such as agent.
	ClaimMachineKind = "machine_kind"
	// ClaimOwner is the user who owns the machine; absent when its app does.
	ClaimOwner = "owner_id"
)

// MaxAssertionLifetime bounds how far ahead of now a machine's assertion
// may expire, so that an assertion that leaks is good for little and its
// jti is kept for little.
const MaxAssertionLifetime = 5 * time.Minute

// assertionLeeway allows the clocks of machines to differ from ward's.
const assertionLeeway = 30 * time.Second

// maxJTI bounds the jti of an assertion, which ward keeps until it expires.
const maxJTI = 256

// Machines signs the access tokens of machines with the access token keys,
// and verifies the assertions they trade for them.
//
// A machine's token is an RFC 9068 access token, like a user's: typ at+jwt,
// its app's ID as audience, verifiable with the keys of
// /.well-known/jwks.json. Its sub is the machine's ID, machine_ and a UUID,
// and principal_type is "machine"; client_id is the machine's ID too, and
// machine_kind its kind. It carries the machine's roles, its organization
// and organization roles as a user's token does, the scopes granted as
// scope, owner_id for a machine a user owns, and the ID of the key that
// signed the assertion as device_id, so that each installation of a machine
// is a device of its own. It has no sid: a machine has no session.
type Machines struct {
	signer *seal.Signer
	// audiences are those an assertion may name: the issuer and its token
	// endpoint.
	audiences []string
	issuer    string
	ttl       time.Duration
	clock     clock.Clock
}

// NewMachines signs as issuer, whose token endpoint is tokenURL, tokens
// that last ttl.
func NewMachines(issuer, tokenURL string, keys Keys, ttl time.Duration, clk clock.Clock) (*Machines, error) {
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: issuer, Keys: keys.Access, TTL: ttl, MaxTTL: ttl, Type: seal.AccessTokenType, Now: clk.Now})
	if err != nil {
		return nil, err
	}
	return &Machines{signer: signer, audiences: []string{issuer, tokenURL}, issuer: issuer, ttl: ttl, clock: clk}, nil
}

// IssueMachine implements machines.TokenIssuer.
func (m *Machines) IssueMachine(ctx context.Context, t machines.MachineToken) (string, time.Duration, error) {
	extra := map[string]any{
		ClaimPrincipal: "machine", "client_id": t.MachineID, ClaimMachineKind: t.Kind, "device_id": t.KeyID,
	}
	if t.OwnerID != (uuid.UUID{}) {
		extra[ClaimOwner] = t.OwnerID.String()
	}
	if len(t.Roles) > 0 {
		extra["roles"] = t.Roles
	}
	if t.OrgID != (uuid.UUID{}) {
		extra["org_id"], extra["org_roles"] = t.OrgID.String(), append([]string{}, t.OrgRoles...)
	}
	token, err := m.signer.Sign(ctx, seal.Token{
		Subject: t.MachineID, Audience: []string{t.AppID.String()}, Scopes: t.Scopes, Extra: extra,
	})
	return token, m.ttl, err
}

// Peek implements machines.AssertionVerifier.
func (m *Machines) Peek(assertion string) (subject, keyID string, ok bool) {
	parts := strings.Split(assertion, ".")
	if len(parts) != 3 || len(assertion) > 16<<10 {
		return "", "", false
	}
	var header struct {
		KID string `json:"kid"`
	}
	var claims struct {
		Subject string `json:"sub"`
	}
	for i, dst := range []any{&header, &claims} {
		raw, err := base64.RawURLEncoding.DecodeString(parts[i])
		if err != nil || json.Unmarshal(raw, dst) != nil {
			return "", "", false
		}
	}
	return claims.Subject, header.KID, header.KID != "" && claims.Subject != ""
}

// Verify implements machines.AssertionVerifier: the assertion is signed with
// key by its algorithm, names the machine as iss and sub and ward as aud,
// expires within MaxAssertionLifetime and has a jti.
func (m *Machines) Verify(ctx context.Context, assertion, subject string, key *machine.Key) (machines.Assertion, error) {
	verifier, err := seal.NewVerifier(seal.VerifierConfig{
		Issuer: subject, Audience: m.audiences, Algorithms: []string{key.Algorithm},
		Keys: seal.StaticKeys(map[string]any{key.ID: key.Public}), Leeway: assertionLeeway, Now: m.clock.Now,
	})
	if err != nil {
		return machines.Assertion{}, err
	}
	claims, err := verifier.Verify(ctx, assertion)
	if errors.Is(err, seal.ErrUnauthenticated) {
		return machines.Assertion{}, fmt.Errorf("%w: %w", machine.ErrInvalidAssertion, err)
	}
	if err != nil {
		return machines.Assertion{}, err
	}
	now := m.clock.Now()
	switch {
	case claims.Subject != subject:
		return machines.Assertion{}, fmt.Errorf("%w: sub is not iss", machine.ErrInvalidAssertion)
	case claims.ID == "" || len(claims.ID) > maxJTI:
		return machines.Assertion{}, fmt.Errorf("%w: no jti", machine.ErrInvalidAssertion)
	case claims.ExpiresAt.After(now.Add(MaxAssertionLifetime + assertionLeeway)):
		return machines.Assertion{}, fmt.Errorf("%w: expires too late", machine.ErrInvalidAssertion)
	}
	// The jti is kept until the assertion can no longer be used, leeway
	// included.
	return machines.Assertion{ID: claims.ID, ExpiresAt: claims.ExpiresAt.Add(assertionLeeway)}, nil
}
