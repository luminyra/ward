package machines

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/machine"
)

// MachineToken lists the claims of a machine's access token.
type MachineToken struct {
	AppID     uuid.UUID
	MachineID string
	Kind      string
	// KeyID is the key that signed the assertion, the token's device.
	KeyID   string
	OwnerID uuid.UUID
	Roles   []string
	OrgID   uuid.UUID
	// OrgRoles are those in OrgID.
	OrgRoles []string
	Scopes   []string
}

// TokenIssuer signs machines' access tokens.
type TokenIssuer interface {
	// IssueMachine returns the signed token and how long it lasts.
	IssueMachine(ctx context.Context, t MachineToken) (string, time.Duration, error)
}

// Assertion is what a verified assertion says.
type Assertion struct {
	// ID is its jti, which works once.
	ID        string
	ExpiresAt time.Time
}

// AssertionVerifier reads what machines sign to get tokens: JWTs of RFC
// 7523, whose iss and sub are the machine's ID and whose kid names its key.
type AssertionVerifier interface {
	// Peek returns the subject and the key ID that an assertion claims,
	// before anything is verified, or false for what is no assertion.
	Peek(assertion string) (subject, keyID string, ok bool)
	// Verify checks the assertion's signature with the key, its issuer and
	// subject, its audience, which must be ward, its lifetime and its jti.
	// It fails with machine.ErrInvalidAssertion.
	Verify(ctx context.Context, assertion, subject string, key *machine.Key) (Assertion, error)
}

// TokenRequest is a machine's request for an access token.
type TokenRequest struct {
	// Assertion is the client_assertion it signed.
	Assertion string
	// ClientID, unless empty, must be the machine's ID.
	ClientID string
	// Scopes are those asked for; none asks for all the machine has.
	Scopes []string
	// Audience, unless empty, must be the machine's app ID.
	Audience string
	// Lookup counts the request before ward reads anything, by where it
	// comes from; nil counts nothing.
	Lookup func() error
}

// Granted is an access token a machine got.
type Granted struct {
	AccessToken string
	ExpiresIn   time.Duration
	Scopes      []string
}

// ErrInvalidTarget means a token was asked for an audience other than the
// machine's app.
var ErrInvalidTarget = errors.New("machines: audience is not the machine's app")

// Token trades a machine's assertion for an access token of its app. An
// assertion that no enabled machine's usable key signed fails with
// machine.ErrInvalidAssertion, a replayed one with machine.ErrReplayed,
// and scopes the machine lacks with machine.ErrInvalidScope.
func (s *Service) Token(ctx context.Context, r TokenRequest) (Granted, error) {
	subject, keyID, ok := s.Assertions.Peek(r.Assertion)
	id, err := machine.ParseID(subject)
	if !ok || err != nil || r.ClientID != "" && r.ClientID != subject {
		return Granted{}, machine.ErrInvalidAssertion
	}
	if r.Lookup != nil {
		if err := r.Lookup(); err != nil {
			return Granted{}, err
		}
	}
	m, err := s.Machines.Get(ctx, id)
	if errors.Is(err, machine.ErrNotFound) {
		return Granted{}, machine.ErrInvalidAssertion
	}
	if err != nil {
		return Granted{}, err
	}
	now := s.Clock.Now()
	key := m.Key(keyID)
	if key == nil || !key.Usable(now) {
		return Granted{}, fmt.Errorf("%w: unknown or expired key", machine.ErrInvalidAssertion)
	}
	a, err := s.Assertions.Verify(ctx, r.Assertion, subject, key)
	if err != nil {
		return Granted{}, err
	}
	// Only now does the request speak for the machine, and count against it.
	if err := s.Throttle.AllowMachine(ctx, id); err != nil {
		return Granted{}, err
	}
	if refused := s.refusal(ctx, m, r); refused != nil {
		return Granted{}, errors.Join(refused, s.record(ctx, id, machine.TokenRejected))
	}
	scopes, err := m.GrantScopes(r.Scopes)
	if err != nil {
		return Granted{}, err
	}
	err = s.Tx.Tx(ctx, func(ctx context.Context) error {
		if err := s.Machines.UseAssertion(ctx, id, a.ID, a.ExpiresAt); err != nil {
			return err
		}
		return s.Machines.KeyUsed(ctx, id, key.ID, now)
	})
	if errors.Is(err, machine.ErrReplayed) {
		return Granted{}, errors.Join(err, s.record(ctx, id, machine.TokenRejected))
	}
	if err != nil {
		return Granted{}, err
	}
	token, ttl, err := s.Tokens.IssueMachine(ctx, MachineToken{
		AppID: m.AppID(), MachineID: m.PublicID(), Kind: m.Kind(), KeyID: key.ID, OwnerID: m.OwnerID(),
		Roles: m.Roles, OrgID: m.OrgID(), OrgRoles: m.OrgRoles, Scopes: scopes,
	})
	if err != nil {
		return Granted{}, err
	}
	return Granted{AccessToken: token, ExpiresIn: ttl, Scopes: scopes}, nil
}

// refusal says why a verified machine gets no token: it is disabled, its
// owner may no longer sign in, or it asked for another app.
func (s *Service) refusal(ctx context.Context, m *machine.Machine, r TokenRequest) error {
	if m.Disabled() {
		return fmt.Errorf("%w: disabled", machine.ErrInvalidAssertion)
	}
	if r.Audience != "" && !strings.EqualFold(r.Audience, m.AppID().String()) {
		return ErrInvalidTarget
	}
	if m.OwnerID() == (uuid.UUID{}) {
		return nil
	}
	owner, err := s.Users.Get(ctx, m.OwnerID())
	if err != nil {
		return err
	}
	if !owner.CanSignIn() {
		return fmt.Errorf("%w: %w", machine.ErrInvalidAssertion, errOwner)
	}
	return nil
}
