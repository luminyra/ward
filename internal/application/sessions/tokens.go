package sessions

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// AccessToken lists the claims of an access token.
type AccessToken struct {
	AppID     uuid.UUID
	UserID    uuid.UUID
	SessionID uuid.UUID
	// Email, Username and Phone are the user's identifiers, any of them
	// empty when the user has none of the kind.
	Email         string
	EmailVerified bool
	Username      string
	Phone         string
	PhoneVerified bool
	// DeviceID and Platform are the session's, either of them empty when
	// the client did not tell.
	DeviceID string
	Platform session.Platform
}

// AccessTokenIssuer signs access tokens.
type AccessTokenIssuer interface {
	// Issue returns the signed token and when it expires.
	Issue(ctx context.Context, t AccessToken) (string, time.Time, error)
}

// Tokens is a signed-in session as the client keeps it.
type Tokens struct {
	AccessToken           string
	AccessTokenExpiresAt  time.Time
	RefreshToken          string
	RefreshTokenExpiresAt time.Time
	// SecondFactor, when set, is all there is: the sign-in waits for it, and
	// there are no tokens yet.
	SecondFactor *SecondFactor
}

// tokens signs an access token for the session's user and pairs it with
// the refresh token.
func (s *Service) tokens(ctx context.Context, of *session.Session, u *user.User, refresh string) (Tokens, error) {
	access, expiresAt, err := s.Issuer.Issue(ctx, AccessToken{
		AppID: of.AppID(), UserID: u.ID(), SessionID: of.ID(), Email: u.Email().String(), EmailVerified: u.EmailVerified(),
		Username: u.Username(), Phone: u.Phone(), PhoneVerified: u.PhoneVerified(),
		DeviceID: of.Device().ID, Platform: of.Device().Platform,
	})
	if err != nil {
		return Tokens{}, err
	}
	return Tokens{
		AccessToken: access, AccessTokenExpiresAt: expiresAt,
		RefreshToken: refresh, RefreshTokenExpiresAt: of.TokenExpiresAt(),
	}, nil
}
