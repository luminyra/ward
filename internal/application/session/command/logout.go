package command

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/ward/pkg/token"
)

// LogoutCommand ends the session of an app's refresh token.
type LogoutCommand struct {
	AppID        uuid.UUID
	RefreshToken string
}

// LogoutHandler runs LogoutCommand.
type LogoutHandler struct {
	sessions session.Repository
	clock    clock.Clock
}

// NewLogoutHandler returns a LogoutHandler.
func NewLogoutHandler(sessions session.Repository, clock clock.Clock) *LogoutHandler {
	return &LogoutHandler{sessions: sessions, clock: clock}
}

// Handle succeeds for unknown and ended sessions: the client is signed out
// either way. It leaves sessions of other apps alone.
func (h *LogoutHandler) Handle(ctx context.Context, cmd LogoutCommand) error {
	if cmd.RefreshToken == "" {
		return nil
	}
	err := h.sessions.UpdateByToken(ctx, token.Hash(cmd.RefreshToken), func(_ context.Context, s *session.Session, _ session.Presented) error {
		if s.AppID() == cmd.AppID {
			s.End(h.clock.Now())
		}
		return nil
	})
	if errors.Is(err, session.ErrInvalidToken) {
		return nil
	}
	return err
}
