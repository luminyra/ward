// Package passkey signs users in with passkeys, as WebAuthn describes: a key
// pair that a device keeps for one domain, and uses once it has seen its
// owner's face, finger or PIN. ward keeps the public half and checks what the
// private half signs.
package passkey

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/veto"
)

const (
	// ChallengeLifetime is how long a registration or a sign-in waits for the
	// device.
	ChallengeLifetime = 5 * time.Minute
	// MaxPerUser bounds the passkeys of one account.
	MaxPerUser = 20
	// challengeBytes is the size of a challenge; WebAuthn asks for 16 or more.
	challengeBytes = 32
)

var (
	// ErrInvalid reports a response that is not what was asked for, or that
	// no passkey ward knows signed.
	ErrInvalid = errors.New("passkey: invalid response")
	// ErrNoChallenge reports a challenge that is unknown, used or expired:
	// ask for another.
	ErrNoChallenge = errors.New("passkey: no such challenge")
	// ErrNotFound reports a passkey the user does not have.
	ErrNotFound = errors.New("passkey: not found")
	// ErrExists reports a passkey registered already.
	ErrExists = errors.New("passkey: already registered")
	// ErrTooMany reports an account with MaxPerUser passkeys.
	ErrTooMany = errors.New("passkey: too many")
)

// Passkey is one that a user registered.
type Passkey struct {
	id     uuid.UUID
	userID uuid.UUID
	// rpID is the domain the passkey belongs to.
	rpID         string
	credentialID []byte
	// publicKey is in PKIX form.
	publicKey []byte
	// signCount is what the authenticator counted last; many count nothing.
	signCount  uint32
	name       string
	createdAt  time.Time
	lastUsedAt *time.Time
}

// Restore rebuilds a stored passkey. Only repositories call it.
func Restore(id, userID uuid.UUID, rpID string, credentialID, publicKey []byte, signCount uint32, name string,
	createdAt time.Time, lastUsedAt *time.Time) *Passkey {
	return &Passkey{
		id: id, userID: userID, rpID: rpID, credentialID: credentialID, publicKey: publicKey, signCount: signCount, name: name,
		createdAt: createdAt, lastUsedAt: lastUsedAt,
	}
}

func (p *Passkey) ID() uuid.UUID          { return p.id }
func (p *Passkey) UserID() uuid.UUID      { return p.userID }
func (p *Passkey) RPID() string           { return p.rpID }
func (p *Passkey) CredentialID() []byte   { return p.credentialID }
func (p *Passkey) PublicKey() []byte      { return p.publicKey }
func (p *Passkey) SignCount() uint32      { return p.signCount }
func (p *Passkey) Name() string           { return p.name }
func (p *Passkey) CreatedAt() time.Time   { return p.createdAt }
func (p *Passkey) LastUsedAt() *time.Time { return p.lastUsedAt }

// Challenge is what a device is asked to sign, once.
type Challenge struct {
	id    uuid.UUID
	appID uuid.UUID
	// userID and sessionID are who registers a passkey, and zero for a
	// sign-in, which anyone may answer.
	userID    uuid.UUID
	sessionID uuid.UUID
	value     []byte
	expiresAt time.Time
}

// NewSignInChallenge asks a device to sign in to the app.
func NewSignInChallenge(appID uuid.UUID, now time.Time) *Challenge {
	value := make([]byte, challengeBytes)
	rand.Read(value)
	return &Challenge{id: uuid.NewV7(), appID: appID, value: value, expiresAt: now.Add(ChallengeLifetime)}
}

// NewRegistrationChallenge asks the device of the user's session for a new
// passkey.
func NewRegistrationChallenge(appID, userID, sessionID uuid.UUID, now time.Time) *Challenge {
	c := NewSignInChallenge(appID, now)
	c.userID, c.sessionID = userID, sessionID
	return c
}

// RestoreChallenge rebuilds a stored challenge. Only repositories call it.
func RestoreChallenge(id, appID, userID, sessionID uuid.UUID, value []byte, expiresAt time.Time) *Challenge {
	return &Challenge{id: id, appID: appID, userID: userID, sessionID: sessionID, value: value, expiresAt: expiresAt}
}

func (c *Challenge) ID() uuid.UUID        { return c.id }
func (c *Challenge) AppID() uuid.UUID     { return c.appID }
func (c *Challenge) UserID() uuid.UUID    { return c.userID }
func (c *Challenge) SessionID() uuid.UUID { return c.sessionID }
func (c *Challenge) Value() []byte        { return c.value }
func (c *Challenge) ExpiresAt() time.Time { return c.expiresAt }

// For reports whether the challenge is one that the user's session asked
// for; a sign-in's is for neither.
func (c *Challenge) For(userID, sessionID uuid.UUID) bool {
	return c.userID == userID && c.sessionID == sessionID
}

// Register makes the passkey that data, a RegistrationResponseJSON, offers
// in answer to the challenge, for the domain rpID from one of the origins.
// It fails with ErrInvalid, and with a validation error for a name too long.
func (c *Challenge) Register(data []byte, rpID string, origins []string, name string, now time.Time) (*Passkey, error) {
	name = strings.TrimSpace(name)
	if err := veto.Field("name", name, veto.MaxRunes(100), veto.Printable); err != nil {
		return nil, err
	}
	if !now.Before(c.expiresAt) {
		return nil, ErrNoChallenge
	}
	credentialID, publicKey, signCount, err := relyingParty{id: rpID, origins: origins, challenge: c.value}.register(data)
	if err != nil {
		return nil, err
	}
	return &Passkey{
		id: uuid.NewV7(), userID: c.userID, rpID: rpID, credentialID: credentialID, publicKey: publicKey, signCount: signCount,
		name: name, createdAt: now,
	}, nil
}

// Assertion is a device's answer to a sign-in challenge, not yet checked.
type Assertion struct{ response response }

// ParseAssertion reads an AuthenticationResponseJSON, failing with
// ErrInvalid.
func ParseAssertion(data []byte) (Assertion, error) {
	r, err := parse(data)
	return Assertion{response: r}, err
}

// CredentialID names the passkey that answered.
func (a Assertion) CredentialID() []byte { return a.response.ID }

// Use checks that p signed the challenge with the assertion, for the domain
// rpID from one of the origins, and records the use. It fails with
// ErrInvalid, as for a count that did not move forward, which a copied
// authenticator shows.
func (p *Passkey) Use(c *Challenge, a Assertion, rpID string, origins []string, now time.Time) error {
	if !now.Before(c.expiresAt) {
		return ErrNoChallenge
	}
	r := a.response
	// A discoverable passkey says whose it is, which a sign-in that named no
	// one needs.
	if p.rpID != rpID || !bytes.Equal(r.ID, p.credentialID) || !bytes.Equal(r.Response.UserHandle, p.userID[:]) {
		return invalid("not the passkey that answered")
	}
	count, err := relyingParty{id: rpID, origins: origins, challenge: c.value}.assert(r, p.publicKey)
	if err != nil {
		return err
	}
	if (count != 0 || p.signCount != 0) && count <= p.signCount {
		return invalid("count %d is not past %d, as a copied authenticator's", count, p.signCount)
	}
	p.signCount, p.lastUsedAt = count, &now
	return nil
}

// The options below are PublicKeyCredentialCreationOptionsJSON and
// PublicKeyCredentialRequestOptionsJSON, which a browser reads with
// PublicKeyCredential.parseCreationOptionsFromJSON and
// parseRequestOptionsFromJSON.

func b64(data []byte) string { return base64.RawURLEncoding.EncodeToString(data) }

func (c *Challenge) timeout(now time.Time) int64 { return c.expiresAt.Sub(now).Milliseconds() }

// CreationOptions asks for a discoverable passkey of the domain rpID, shown
// as rpName, for the account that the device will list as userName, not
// among those it has already.
func (c *Challenge) CreationOptions(rpID, rpName, userName, displayName string, have []*Passkey, now time.Time) map[string]any {
	params := []any{}
	for _, alg := range []int{algES256, algEdDSA, algRS256} {
		params = append(params, map[string]any{"type": "public-key", "alg": alg})
	}
	exclude := []any{}
	for _, p := range have {
		if p.rpID == rpID {
			exclude = append(exclude, map[string]any{"type": "public-key", "id": b64(p.credentialID)})
		}
	}
	if displayName == "" {
		displayName = userName
	}
	return map[string]any{
		"rp":                 map[string]any{"id": rpID, "name": rpName},
		"user":               map[string]any{"id": b64(c.userID[:]), "name": userName, "displayName": displayName},
		"challenge":          b64(c.value),
		"pubKeyCredParams":   params,
		"timeout":            c.timeout(now),
		"excludeCredentials": exclude,
		"attestation":        "none",
		"authenticatorSelection": map[string]any{
			"residentKey": "required", "requireResidentKey": true, "userVerification": "required",
		},
	}
}

// RequestOptions asks for any passkey of the domain rpID that the device
// holds.
func (c *Challenge) RequestOptions(rpID string, now time.Time) map[string]any {
	return map[string]any{
		"challenge": b64(c.value), "rpId": rpID, "timeout": c.timeout(now), "userVerification": "required",
		"allowCredentials": []any{},
	}
}

// Repository stores passkeys. Removing a user removes theirs. Their
// changes are made under the user's lock.
type Repository interface {
	// Add stores a passkey, failing with ErrExists for a credential ID that
	// the domain has already.
	Add(ctx context.Context, p *Passkey) error
	// Find returns the domain's passkey of the credential ID, or ErrNotFound.
	Find(ctx context.Context, rpID string, credentialID []byte) (*Passkey, error)
	// OfUser returns the user's passkeys of every domain, oldest first.
	OfUser(ctx context.Context, userID uuid.UUID) ([]*Passkey, error)
	// Used records p's count and when it was used.
	Used(ctx context.Context, p *Passkey) error
	// Delete removes the user's passkey, or fails with ErrNotFound.
	Delete(ctx context.Context, userID, id uuid.UUID) error
	// DeleteAllOfUser removes the user's passkeys and counts them.
	DeleteAllOfUser(ctx context.Context, userID uuid.UUID) (int64, error)
}

// ChallengeRepository stores the challenges that wait for a device.
type ChallengeRepository interface {
	Add(ctx context.Context, c *Challenge) error
	// Take removes and returns the app's challenge, so that it is answered
	// once, or fails with ErrNoChallenge.
	Take(ctx context.Context, appID, id uuid.UUID) (*Challenge, error)
}

// Request is a challenge as it goes to a client.
type Request struct {
	// ChallengeID names it when the device has answered.
	ChallengeID uuid.UUID
	// Options are what the client hands the device.
	Options   map[string]any
	ExpiresAt time.Time
}

// Request is the challenge with the options made for it.
func (c *Challenge) Request(options map[string]any) Request {
	return Request{ChallengeID: c.id, Options: options, ExpiresAt: c.expiresAt}
}
