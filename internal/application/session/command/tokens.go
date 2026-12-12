// Package command holds the use cases that start, refresh and end
// sessions.
package command

import (
	"context"
	"time"

	"github.com/luminyra/ward/internal/application/session/port"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// Tokens is a signed-in session as the client keeps it.
type Tokens struct {
	AccessToken           string
	AccessTokenExpiresAt  time.Time
	RefreshToken          string
	RefreshTokenExpiresAt time.Time
}

// tokens signs an access token for the session's user and pairs it with
// the refresh token.
func tokens(ctx context.Context, issuer port.AccessTokenIssuer, s *session.Session, u *user.User, refresh string) (Tokens, error) {
	access, expiresAt, err := issuer.Issue(ctx, port.AccessToken{
		AppID: s.AppID(), UserID: u.ID(), SessionID: s.ID(), Email: u.Email().String(), EmailVerified: u.EmailVerified(),
	})
	if err != nil {
		return Tokens{}, err
	}
	return Tokens{
		AccessToken: access, AccessTokenExpiresAt: expiresAt,
		RefreshToken: refresh, RefreshTokenExpiresAt: s.TokenExpiresAt(),
	}, nil
}
