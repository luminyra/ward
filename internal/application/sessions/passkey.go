package sessions

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/errs"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/passkey"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// PasskeyCredentials sign in with a passkey.
type PasskeyCredentials struct {
	AppID       uuid.UUID
	ChallengeID string
	// Credential is the device's AuthenticationResponseJSON.
	Credential []byte
	Device     session.Device
}

// BeginPasskey asks for a passkey of the app's domain, any that the device
// holds, so that no one need say who they are first. It fails with
// app.ErrMethodDisabled unless the app takes passkeys.
func (s *Service) BeginPasskey(ctx context.Context, appID uuid.UUID) (passkey.Request, error) {
	a, err := s.passkeyApp(ctx, appID)
	if err != nil {
		return passkey.Request{}, err
	}
	now := s.Clock.Now()
	c := passkey.NewSignInChallenge(a.ID(), now)
	if err := s.PasskeyChallenges.Add(ctx, c); err != nil {
		return passkey.Request{}, err
	}
	return c.Request(c.RequestOptions(a.Passkeys().RPID, now)), nil
}

// SignInWithPasskey signs in the account whose passkey answered BeginPasskey.
// A passkey is both factors at once, what the user has and what they are or
// know, so no second factor is asked for. It fails with passkey.ErrNoChallenge
// for a challenge that is unknown, answered or expired, with
// passkey.ErrInvalid, as for a disabled account, and as Login does when the
// policy refuses.
func (s *Service) SignInWithPasskey(ctx context.Context, c PasskeyCredentials) (Tokens, error) {
	if err := veto.All(
		veto.Field("challenge_id", c.ChallengeID, veto.Required),
		veto.Field("credential", len(c.Credential), veto.Required),
		veto.Field("device", c.Device, session.Device.Validate),
	); err != nil {
		return Tokens{}, err
	}
	a, err := s.passkeyApp(ctx, c.AppID)
	if err != nil {
		return Tokens{}, err
	}
	id, err := uuid.Parse(c.ChallengeID)
	if err != nil {
		return Tokens{}, passkey.ErrNoChallenge
	}
	// Taken first, so that a challenge is answered once, rightly or not.
	challenge, err := s.PasskeyChallenges.Take(ctx, a.ID(), id)
	if err != nil {
		return Tokens{}, err
	}
	// A registration's challenge is its user's alone.
	if !challenge.For(uuid.UUID{}, uuid.UUID{}) {
		return Tokens{}, passkey.ErrNoChallenge
	}
	answer, err := passkey.ParseAssertion(c.Credential)
	if err != nil {
		return Tokens{}, err
	}
	rpID := a.Passkeys().RPID
	found, err := s.Passkeys.Find(ctx, rpID, answer.CredentialID())
	if errors.Is(err, passkey.ErrNotFound) {
		return Tokens{}, errs.Wrap(passkey.ErrInvalid, "unknown passkey")
	}
	if err != nil {
		return Tokens{}, err
	}
	t, err := s.open(ctx, a, uuid.NewV7(), found.UserID(), c.Device, bothFactors, func(ctx context.Context, current *user.User) (*user.User, error) {
		// Again, under the user's lock, for the count it has now.
		p, err := s.Passkeys.Find(ctx, rpID, answer.CredentialID())
		if errors.Is(err, passkey.ErrNotFound) || err == nil && p.UserID() != current.ID() {
			return nil, passkey.ErrInvalid
		}
		if err != nil {
			return nil, err
		}
		// Apps of other pools may have the same domain, and the device offers
		// the passkeys of all of them.
		if current.PoolID() != a.PoolID() {
			return nil, errs.Wrap(passkey.ErrInvalid, "the account is of another pool")
		}
		if err := p.Use(challenge, answer, rpID, a.PasskeyOriginsWith(s.Origin), s.Clock.Now()); err != nil {
			return nil, err
		}
		return current, s.Passkeys.Used(ctx, p)
	})
	if errors.Is(err, session.ErrInvalidCredentials) && !isDisabled(err) {
		return Tokens{}, errs.Wrap(passkey.ErrInvalid, "the account may not sign in")
	}
	return t, err
}

// passkeyApp returns the app, which must take passkeys.
func (s *Service) passkeyApp(ctx context.Context, appID uuid.UUID) (*app.App, error) {
	a, err := s.Apps.Get(ctx, appID)
	if err != nil {
		return nil, err
	}
	if a.Passkeys().RPID == "" {
		return nil, app.ErrMethodDisabled
	}
	return a, nil
}
