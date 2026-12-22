package sessions

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/org"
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
	// Roles are the user's in the app. OrgID is the organization the session
	// speaks for, or zero, and OrgRoles the user's roles in it.
	Roles    []string
	OrgID    uuid.UUID
	OrgRoles []string
}

// Roles reads what a user may be, for their tokens; org.Repository implements
// it.
type Roles interface {
	// AppRoles returns the user's roles in the app, which may be none.
	AppRoles(ctx context.Context, appID, userID uuid.UUID) ([]string, error)
	// MemberRoles fails with org.ErrNotMember for a user who is none.
	MemberRoles(ctx context.Context, orgID, userID uuid.UUID) ([]string, error)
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
	// NewPassword, when set, is likewise all there is: the password was
	// right but temporary, and this token sets the user's own with
	// accounts.Service.ResetPassword. Only ward's login page gets one.
	NewPassword string
}

// tokens signs an access token for the session's user and pairs it with
// the refresh token.
func (s *Service) tokens(ctx context.Context, of *session.Session, u *user.User, refresh string) (Tokens, error) {
	claims := AccessToken{
		AppID: of.AppID(), UserID: u.ID(), SessionID: of.ID(), Email: u.Email().String(), EmailVerified: u.EmailVerified(),
		Username: u.Username(), Phone: u.Phone(), PhoneVerified: u.PhoneVerified(),
		DeviceID: of.Device().ID, Platform: of.Device().Platform,
	}
	if err := s.grant(ctx, &claims, of.Organization()); err != nil {
		return Tokens{}, err
	}
	access, expiresAt, err := s.Issuer.Issue(ctx, claims)
	if err != nil {
		return Tokens{}, err
	}
	return Tokens{
		AccessToken: access, AccessTokenExpiresAt: expiresAt,
		RefreshToken: refresh, RefreshTokenExpiresAt: of.TokenExpiresAt(),
	}, nil
}

// grant gives the token the user's roles, and the organization's unless the
// user has since left it.
func (s *Service) grant(ctx context.Context, t *AccessToken, orgID uuid.UUID) error {
	var err error
	if t.Roles, err = s.Roles.AppRoles(ctx, t.AppID, t.UserID); err != nil || orgID == (uuid.UUID{}) {
		return err
	}
	roles, err := s.Roles.MemberRoles(ctx, orgID, t.UserID)
	switch {
	case errors.Is(err, org.ErrNotMember):
		return nil
	case err != nil:
		return err
	}
	t.OrgID, t.OrgRoles = orgID, roles
	return nil
}
