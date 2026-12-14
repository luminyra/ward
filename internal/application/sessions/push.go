package sessions

import (
	"context"
	"errors"
	"slices"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// SetPush sets where push notifications reach the device of the caller's
// session, or clears it when the target's token is empty. A token that
// another session of the app holds moves to this one, as when another user
// signs in on the device. It fails with session.ErrInvalidAccessToken when
// the session has ended, and reports an invalid target as a validation
// error.
func (s *Service) SetPush(ctx context.Context, who session.Identity, p session.PushTarget) error {
	if p.Token == "" {
		p = session.PushTarget{}
	} else if err := p.Validate(); err != nil {
		return err
	}
	now := s.Clock.Now()
	return s.Tx.Tx(ctx, func(ctx context.Context) error {
		if !p.IsZero() {
			if err := s.Sessions.DropPushToken(ctx, who.AppID, p, who.SessionID); err != nil {
				return err
			}
		}
		err := s.Sessions.Update(ctx, who.SessionID, func(_ context.Context, found *session.Session) error {
			if found.UserID() != who.UserID || found.AppID() != who.AppID || !found.Open(now) {
				return session.ErrInvalidAccessToken
			}
			found.SetPush(p, now)
			return nil
		})
		if errors.Is(err, session.ErrNotFound) {
			return session.ErrInvalidAccessToken
		}
		return err
	})
}

// PushTargets returns the open sessions of the app's user that have a push
// target, oldest first. It fails with user.ErrNotFound for a user the app
// does not have.
func (s *Service) PushTargets(ctx context.Context, appID, userID uuid.UUID) ([]*session.Session, error) {
	u, err := s.Users.Get(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.AppID() != appID {
		return nil, user.ErrNotFound
	}
	open, err := s.Sessions.OpenOfUser(ctx, userID, s.Clock.Now())
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(open, func(o *session.Session) bool { return o.Push().IsZero() }), nil
}

// UnregisterPush clears a token that its provider no longer accepts from
// the app's sessions. A token that no session holds is no error.
func (s *Service) UnregisterPush(ctx context.Context, appID uuid.UUID, provider session.PushProvider, token string) error {
	if err := veto.All(
		veto.Field("provider", provider, veto.OneOf(session.PushProviders...)),
		veto.Field("token", token, veto.Required),
	); err != nil {
		return err
	}
	return s.Sessions.DropPushToken(ctx, appID, session.PushTarget{Provider: provider, Token: token}, uuid.UUID{})
}
