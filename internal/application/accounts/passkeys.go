package accounts

import (
	"context"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/passkey"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// NewPasskey is a device's answer to BeginPasskey.
type NewPasskey struct {
	ChallengeID string
	// Credential is the RegistrationResponseJSON.
	Credential []byte
	// Name is what the user calls it, such as their phone's name.
	Name string
}

// ListPasskeys returns the account's passkeys, oldest first.
func (s *Service) ListPasskeys(ctx context.Context, who session.Identity) ([]*passkey.Passkey, error) {
	return s.Passkeys.OfUser(ctx, who.UserID)
}

// BeginPasskey asks the device of the caller for a new passkey of the app's
// domain. The caller confirms it as for SetUsername. It fails with
// app.ErrMethodDisabled unless the app takes passkeys, as EnrollTOTP does for
// an account that may not be its owner's yet, and with passkey.ErrTooMany.
func (s *Service) BeginPasskey(ctx context.Context, who session.Identity, password string) (passkey.Request, error) {
	u, err := s.sensitive(ctx, who, password)
	if err != nil {
		return passkey.Request{}, err
	}
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return passkey.Request{}, err
	}
	rpID := a.Passkeys().RPID
	if rpID == "" {
		return passkey.Request{}, app.ErrMethodDisabled
	}
	var (
		c    *passkey.Challenge
		have []*passkey.Passkey
	)
	now := s.Clock.Now()
	err = s.confirmed(ctx, who, u, func(ctx context.Context, current *user.User) error {
		if err := proven(current); err != nil {
			return err
		}
		if have, err = s.roomForPasskey(ctx, current.ID()); err != nil {
			return err
		}
		c = passkey.NewRegistrationChallenge(a.ID(), current.ID(), who.SessionID, now)
		return s.PasskeyChallenges.Add(ctx, c)
	})
	if err != nil {
		return passkey.Request{}, err
	}
	return c.Request(c.CreationOptions(rpID, a.Name(), u.Handle().String(), u.DisplayName(), have, now)), nil
}

// CreatePasskey keeps the passkey the device made, and mails a notice. It
// fails with passkey.ErrNoChallenge unless the calling session asked for the
// challenge in the last passkey.ChallengeLifetime and has not answered it,
// with passkey.ErrInvalid, passkey.ErrExists and as BeginPasskey does.
func (s *Service) CreatePasskey(ctx context.Context, who session.Identity, n NewPasskey) (*passkey.Passkey, error) {
	if err := veto.All(
		veto.Field("challenge_id", n.ChallengeID, veto.Required),
		veto.Field("credential", len(n.Credential), veto.Required),
	); err != nil {
		return nil, err
	}
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return nil, err
	}
	if a.Passkeys().RPID == "" {
		return nil, app.ErrMethodDisabled
	}
	u, err := s.Users.Get(ctx, who.UserID)
	if err != nil {
		return nil, err
	}
	id, err := uuid.Parse(n.ChallengeID)
	if err != nil {
		return nil, passkey.ErrNoChallenge
	}
	c, err := s.PasskeyChallenges.Take(ctx, a.ID(), id)
	if err != nil {
		return nil, err
	}
	if !c.For(who.UserID, who.SessionID) {
		return nil, passkey.ErrNoChallenge
	}
	made, err := c.Register(n.Credential, a.Passkeys().RPID, a.PasskeyOrigins(), n.Name, s.Clock.Now())
	if err != nil {
		return nil, err
	}
	err = s.confirmed(ctx, who, u, func(ctx context.Context, current *user.User) error {
		if err := proven(current); err != nil {
			return err
		}
		if _, err := s.roomForPasskey(ctx, current.ID()); err != nil {
			return err
		}
		if err := s.Passkeys.Add(ctx, made); err != nil {
			return err
		}
		if err := s.record(ctx, current.ID(), activity.PasskeyAdded); err != nil {
			return err
		}
		return s.notify(ctx, a, PasskeyAddedMail, current.Email())
	})
	if err != nil {
		return nil, err
	}
	return made, nil
}

// DeletePasskey removes a passkey of the account, so that it signs in no
// more, and mails a notice. The caller confirms it as for SetUsername. It
// fails with passkey.ErrNotFound.
func (s *Service) DeletePasskey(ctx context.Context, who session.Identity, passkeyID, password string) error {
	id, err := uuid.Parse(passkeyID)
	if err != nil {
		return passkey.ErrNotFound
	}
	u, err := s.sensitive(ctx, who, password)
	if err != nil {
		return err
	}
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return err
	}
	return s.confirmed(ctx, who, u, func(ctx context.Context, current *user.User) error {
		if err := s.Passkeys.Delete(ctx, current.ID(), id); err != nil {
			return err
		}
		if err := s.record(ctx, current.ID(), activity.PasskeyRemoved); err != nil {
			return err
		}
		return s.notify(ctx, a, PasskeyRemovedMail, current.Email())
	})
}

// roomForPasskey returns the user's passkeys, failing with passkey.ErrTooMany
// when they may have no more.
func (s *Service) roomForPasskey(ctx context.Context, userID uuid.UUID) ([]*passkey.Passkey, error) {
	have, err := s.Passkeys.OfUser(ctx, userID)
	if err == nil && len(have) >= passkey.MaxPerUser {
		err = passkey.ErrTooMany
	}
	return have, err
}
