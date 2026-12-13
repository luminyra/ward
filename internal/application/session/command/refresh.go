package command

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/ward/pkg/token"
)

// RefreshCommand exchanges an app's refresh token for new tokens.
type RefreshCommand struct {
	AppID        uuid.UUID
	RefreshToken string
}

// RefreshHandler runs RefreshCommand.
type RefreshHandler struct {
	users    user.Repository
	sessions session.Repository
	issuer   AccessTokenIssuer
	policy   session.Policy
	clock    clock.Clock
}

// NewRefreshHandler returns a RefreshHandler.
func NewRefreshHandler(users user.Repository, sessions session.Repository, issuer AccessTokenIssuer,
	policy session.Policy, clock clock.Clock) *RefreshHandler {
	return &RefreshHandler{users: users, sessions: sessions, issuer: issuer, policy: policy, clock: clock}
}

// Handle fails with session.ErrInvalidToken for every refresh token it
// does not accept. A user who was disabled or deleted loses the session.
// A token replaced within the policy's reuse grace is accepted; see
// session.Session.Refresh.
func (h *RefreshHandler) Handle(ctx context.Context, cmd RefreshCommand) (Tokens, error) {
	if cmd.RefreshToken == "" {
		return Tokens{}, session.ErrInvalidToken
	}
	digest := token.Hash(cmd.RefreshToken)
	now := h.clock.Now()
	var (
		s       *session.Session
		u       *user.User
		refresh string
	)
	// The user is read in the session's transaction, so a refresh holds one
	// database connection, never one while it waits for another.
	err := h.sessions.UpdateByToken(ctx, digest, func(ctx context.Context, found *session.Session, presented session.Presented) error {
		s = found
		var err error
		if refresh, err = found.Refresh(cmd.AppID, presented, now, h.policy); err != nil {
			return err
		}
		u, err = h.users.Get(ctx, found.UserID())
		if errors.Is(err, user.ErrNotFound) || (err == nil && !u.CanSignIn()) {
			found.End(now)
			return session.ErrInvalidToken
		}
		return err
	})
	if err != nil {
		return Tokens{}, err
	}
	return tokens(ctx, h.issuer, s, u, refresh)
}
