package sessions

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// PushTarget is a registered push token with the session that registered it.
type PushTarget struct {
	Session *session.Session
	session.PushRegistration
}

// SetPush sets where push notifications of the target's provider reach the
// device of the caller's session. An empty token clears the session's one of
// the provider, or all of them when the provider is empty too. A token that
// another session of the app holds moves to this one, as when another user
// signs in on the device. It fails with session.ErrInvalidAccessToken when
// the session has ended, and reports an invalid target as a validation
// error.
func (s *Service) SetPush(ctx context.Context, who session.Identity, p session.PushTarget) error {
	var err error
	switch {
	case p.Token != "":
		err = p.Validate()
	case p.Provider != "":
		err = veto.Field("provider", p.Provider, veto.OneOf(session.PushProviders...))
	}
	if err != nil {
		return err
	}
	now := s.Clock.Now()
	return s.Tx.Tx(ctx, func(ctx context.Context) error {
		// The update locks the session, so that it does not end meanwhile.
		err := s.Sessions.Update(ctx, who.SessionID, func(ctx context.Context, found *session.Session) error {
			if found.UserID() != who.UserID || found.AppID() != who.AppID || !found.Open(now) {
				return session.ErrInvalidAccessToken
			}
			if p.Token == "" {
				_, err := s.Pushes.Remove(ctx, who.SessionID, p.Provider, now)
				return err
			}
			_, err := s.Pushes.Put(ctx, who.AppID, session.PushRegistration{SessionID: who.SessionID, PushTarget: p, SetAt: now})
			return err
		})
		if errors.Is(err, session.ErrNotFound) {
			return session.ErrInvalidAccessToken
		}
		return err
	})
}

// PushRegistrations returns the push tokens of the caller's open sessions.
func (s *Service) PushRegistrations(ctx context.Context, who session.Identity) ([]session.PushRegistration, error) {
	return s.Pushes.OfUser(ctx, who.UserID, s.Clock.Now())
}

// PushTargets returns the push tokens of the user's open sessions in the app,
// the oldest session first. It fails with user.ErrNotFound for a user whom the
// app's pool does not have.
func (s *Service) PushTargets(ctx context.Context, appID, userID uuid.UUID) ([]PushTarget, error) {
	a, err := s.Apps.Get(ctx, appID)
	if err != nil {
		return nil, err
	}
	u, err := s.Users.Get(ctx, userID)
	if err != nil {
		return nil, err
	}
	if u.PoolID() != a.PoolID() {
		return nil, user.ErrNotFound
	}
	now := s.Clock.Now()
	registrations, err := s.Pushes.OfUser(ctx, userID, now)
	if err != nil {
		return nil, err
	}
	open, err := s.Sessions.OpenOfUser(ctx, userID, now)
	if err != nil {
		return nil, err
	}
	byID := make(map[uuid.UUID]*session.Session, len(open))
	for _, o := range of(appID, open) {
		byID[o.ID()] = o
	}
	targets := make([]PushTarget, 0, len(registrations))
	for _, r := range registrations {
		// The sessions of other apps, and one that ended between the two
		// reads, are left out.
		if o := byID[r.SessionID]; o != nil {
			targets = append(targets, PushTarget{Session: o, PushRegistration: r})
		}
	}
	return targets, nil
}

// UnregisterPush forgets a token that its provider no longer accepts. A token
// that no session holds is no error.
func (s *Service) UnregisterPush(ctx context.Context, appID uuid.UUID, provider session.PushProvider, token string) error {
	if err := session.ValidatePushToken(provider, token); err != nil {
		return err
	}
	_, err := s.Pushes.Drop(ctx, appID, provider, token, s.Clock.Now())
	return err
}
