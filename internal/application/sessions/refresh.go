package sessions

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/oauth"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// RefreshOption changes the session that Refresh continues.
type RefreshOption func(*refreshing)

type refreshing struct {
	organization  *uuid.UUID
	authenticated bool
	// clientID and resource are those of a registered client.
	clientID uuid.UUID
	resource string
}

// Authenticated says that the app proved itself with its secret key, which a
// confidential session asks for.
func Authenticated() RefreshOption {
	return func(r *refreshing) { r.authenticated = true }
}

// InOrganization switches the session to an organization of the user's, or out
// of any with the zero ID. Refresh then fails with org.ErrNotMember for a user
// who is not in it, and leaves the refresh token usable.
func InOrganization(id uuid.UUID) RefreshOption {
	return func(r *refreshing) { r.organization = &id }
}

// ByClient says that a registered client asks rather than an app itself, for
// the resource or, with "", without naming one. Refresh then takes the zero app
// ID. It fails with session.ErrInvalidToken for a session that is not the
// client's, and with oauth.ErrInvalidTarget for another resource than the
// session's.
func ByClient(clientID uuid.UUID, resource string) RefreshOption {
	return func(r *refreshing) { r.clientID, r.resource = clientID, resource }
}

// Refresh exchanges an app's refresh token for new tokens. It fails with
// session.ErrInvalidToken for every refresh token it does not accept. A user who was disabled or deleted loses the session.
// A token replaced within the policy's reuse grace is accepted; see
// session.Session.Refresh.
func (s *Service) Refresh(ctx context.Context, appID uuid.UUID, refreshToken string, options ...RefreshOption) (Tokens, error) {
	var changes refreshing
	for _, option := range options {
		option(&changes)
	}
	if refreshToken == "" {
		return Tokens{}, session.ErrInvalidToken
	}
	digest := seal.HashOpaqueToken(refreshToken)
	now := s.Clock.Now()
	var (
		current *session.Session
		u       *user.User
		refresh string
	)
	// The user is read in the session's transaction, so a refresh holds one
	// database connection, never one while it waits for another.
	err := s.Sessions.UpdateByToken(ctx, digest, func(ctx context.Context, found *session.Session, presented session.Presented) error {
		current = found
		// Before anything is made of the token, so that only its owner's reuse
		// of it counts.
		if found.ClientID() != changes.clientID {
			return session.ErrInvalidToken
		}
		if found.ClientID() != (uuid.UUID{}) {
			if changes.resource != "" && changes.resource != found.Resource() {
				return oauth.ErrInvalidTarget
			}
			if !s.serves(found.Resource(), found.AppID()) {
				return session.ErrInvalidToken
			}
			appID = found.AppID()
		}
		// Refused before the token is rotated, which stays good.
		if found.AppID() == appID && found.EndedAt() == nil && found.IsConfidential() && !changes.authenticated {
			return session.ErrClientRequired
		}
		// A session of another app is refused whatever its policy.
		a, err := s.Apps.Get(ctx, found.AppID())
		if err != nil {
			return err
		}
		if refresh, err = found.Refresh(appID, presented, now, s.policyOf(a)); err != nil {
			if errors.Is(err, session.ErrTokenReused) {
				if recordErr := s.record(ctx, found.UserID(), activity.TokenReused); recordErr != nil {
					return recordErr
				}
			}
			return err
		}
		found.Seen(activity.ClientFrom(ctx), now)
		u, err = s.Users.Get(ctx, found.UserID())
		switch {
		case errors.Is(err, user.ErrNotFound):
			found.End(now, session.UserDeleted)
			return session.ErrInvalidToken
		case err == nil && !u.CanSignIn():
			found.End(now, session.UserDisabled)
			return session.ErrInvalidToken
		}
		if err != nil || changes.organization == nil {
			return err
		}
		// A refusal keeps the token, which this has not yet rotated.
		if id := *changes.organization; id != (uuid.UUID{}) {
			if _, err := s.Roles.MemberRoles(ctx, id, u.ID()); err != nil {
				return err
			}
		}
		found.SwitchOrganization(*changes.organization)
		return nil
	})
	if err != nil {
		return Tokens{}, err
	}
	return s.tokens(ctx, current, u, refresh)
}
