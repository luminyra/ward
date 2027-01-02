package sessions

import (
	"context"
	"errors"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/oauth"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// IDToken lists the claims of an ID token. What the scopes did not ask for is
// empty.
type IDToken struct {
	AppID     uuid.UUID
	UserID    uuid.UUID
	SessionID uuid.UUID
	Nonce     string
	// AuthTime is when the user signed on at ward.
	AuthTime      time.Time
	Email         string
	EmailVerified bool
	Username      string
	DisplayName   string
	// Picture is a URL.
	Picture       string
	Phone         string
	PhoneVerified bool
	// Roles are the user's in the app.
	Roles []string
}

// IDTokenIssuer signs ID tokens.
type IDTokenIssuer interface {
	IssueID(ctx context.Context, t IDToken) (string, error)
}

// Authorization is what an app asks of a signed-on user.
type Authorization struct {
	AppID       uuid.UUID
	RedirectURI string
	// Challenge is the S256 PKCE challenge.
	Challenge string
	Nonce     string
	Scopes    []string
	// ClientID is the registered client that asks and Resource what for, or
	// both zero when the app itself does.
	ClientID uuid.UUID
	Resource string
	// OrganizationID is the organization of the user's that the session is to
	// speak for, or zero for none.
	OrganizationID uuid.UUID
}

// Authorize grants the app what it asks, for the user of the sign-on, and
// returns the code that the browser carries back. It fails with
// org.ErrNotMember for an organization that the user is not in.
func (s *Service) Authorize(ctx context.Context, signOn *session.Session, a Authorization) (string, error) {
	if a.OrganizationID != (uuid.UUID{}) {
		if _, err := s.Roles.MemberRoles(ctx, a.OrganizationID, signOn.UserID()); err != nil {
			return "", err
		}
	}
	code, plain := oauth.NewCode(oauth.Grant{
		AppID: a.AppID, UserID: signOn.UserID(), SignOnID: signOn.ID(), RedirectURI: a.RedirectURI, Challenge: a.Challenge,
		Nonce: a.Nonce, Scopes: a.Scopes, AuthTime: signOn.CreatedAt(), ClientID: a.ClientID, Resource: a.Resource,
		OrganizationID: a.OrganizationID,
	}, s.Clock.Now())
	if err := s.AuthCodes.Add(ctx, code); err != nil {
		return "", err
	}
	return plain, nil
}

// CodeExchange trades an authorization code for tokens.
type CodeExchange struct {
	// AppID is zero for a registered client, whose code says the app.
	AppID       uuid.UUID
	Code        string
	RedirectURI string
	Verifier    string
	// Authenticated says that the app gave its secret key, which refreshing
	// the session then takes too.
	Authenticated bool
	// Client is the registered client that asks, or nil for an app itself.
	// Resource is the one it names, or "" for none.
	Client   *oauth.Client
	Resource string
}

// Granted is a session an app got through the authorization code flow.
type Granted struct {
	Tokens
	// IDToken is empty unless the openid scope was asked for.
	IDToken string
	Scopes  []string
}

// Exchange trades a code, once, for a session of the app: the sign-on's user,
// by the app's login policy, whose platform rules take no part since no device
// is named. It fails with oauth.ErrInvalidGrant for a code, redirect URI or
// verifier that does not fit, and when the sign-on has ended or the account
// may not be used. A code traded a second time ends the session it was first
// traded for.
//
// A registered client gets a session of its own: it goes by the client's name,
// signing the browser out leaves it open, and the login policy counts it among
// those of registered clients alone, so that it takes the place of none of the
// app's.
func (s *Service) Exchange(ctx context.Context, c CodeExchange) (Granted, error) {
	now := s.Clock.Now()
	digest := seal.HashOpaqueToken(c.Code)
	// Reserved with the code, so that a second use can end the session even
	// while it is still being started.
	sessionID := uuid.NewV7()
	var code oauth.Code
	reused := false
	err := s.AuthCodes.Redeem(ctx, digest, func(found *oauth.Code) error {
		if err := s.issuedTo(found, &c); err != nil {
			return err
		}
		err := found.Redeem(c.AppID, c.RedirectURI, c.Verifier, now)
		code = *found
		switch {
		case errors.Is(err, oauth.ErrCodeReused):
			reused, found.SessionID = true, uuid.UUID{}
			return nil
		case err == nil:
			found.SessionID = sessionID
		}
		return err
	})
	if err != nil {
		return Granted{}, err
	}
	if reused {
		return Granted{}, s.revokeGrant(ctx, code)
	}
	a, err := s.Apps.Get(ctx, code.AppID)
	if err != nil {
		return Granted{}, err
	}
	signOn, err := s.openSignOn(ctx, code.SignOnID)
	if err != nil {
		return Granted{}, err
	}
	var device session.Device
	if c.Client != nil {
		device.Name = c.Client.Name
	} else {
		// The browser that signed on, rather than the backend that asks.
		ctx = activity.WithClient(ctx, signOn.Client())
	}
	var signedID string
	tokens, err := s.open(ctx, a, sessionID, code.UserID, device, bothFactors,
		func(ctx context.Context, u *user.User) (*user.User, error) {
			// Again, under the user's lock, under which sign-ons are ended and
			// a second use calls the session off.
			if _, err := s.openSignOn(ctx, code.SignOnID); err != nil {
				return nil, err
			}
			reserved, err := s.AuthCodes.SessionOf(ctx, digest)
			if err != nil {
				return nil, err
			}
			if reserved != sessionID || u.PoolID() != a.PoolID() {
				return nil, oauth.ErrInvalidGrant
			}
			return u, nil
		}, func(ctx context.Context, of *session.Session, current *user.User) error {
			if c.Client != nil {
				of.GiveTo(c.Client.ID, code.Resource)
			} else {
				of.StartFrom(signOn.ID())
			}
			// Its tokens say so only while the user is a member.
			of.SwitchOrganization(code.OrganizationID)
			of.AuthenticatedOn(code.AuthTime)
			if c.Authenticated {
				of.MakeConfidential()
			}
			if !slices.Contains(code.Scopes, oauth.ScopeOpenID) {
				return nil
			}
			claims := idToken(a, current, of, code)
			roles, err := s.Roles.AppRoles(ctx, a.ID(), current.ID())
			if err != nil {
				return err
			}
			claims.Roles = roles
			signedID, err = s.IDs.IssueID(ctx, claims)
			return err
		})
	if errors.Is(err, session.ErrInvalidCredentials) {
		return Granted{}, oauth.ErrInvalidGrant
	}
	if err != nil {
		return Granted{}, err
	}
	return Granted{Tokens: tokens, Scopes: code.Scopes, IDToken: signedID}, nil
}

// issuedTo checks that the code is the caller's, and for a registered client
// that its resource is still one of the same app, which c then names.
func (s *Service) issuedTo(code *oauth.Code, c *CodeExchange) error {
	if c.Client == nil {
		return code.IssuedTo(uuid.UUID{}, "")
	}
	if err := code.IssuedTo(c.Client.ID, c.Resource); err != nil {
		return err
	}
	if !s.serves(code.Resource, code.AppID) {
		return oauth.ErrInvalidGrant
	}
	c.AppID = code.AppID
	return nil
}

// serves reports whether registered clients may still have the app for the
// resource.
func (s *Service) serves(resource string, appID uuid.UUID) bool {
	configured, ok := s.Resources[resource]
	return ok && configured == appID
}

// openSignOn returns the sign-on, which must still be open, or fails with
// oauth.ErrInvalidGrant.
func (s *Service) openSignOn(ctx context.Context, id uuid.UUID) (*session.Session, error) {
	found, err := s.Sessions.Get(ctx, id)
	if errors.Is(err, session.ErrNotFound) || err == nil && !found.Open(s.Clock.Now()) {
		return nil, oauth.ErrInvalidGrant
	}
	return found, err
}

// revokeGrant ends the session a reused code was traded for, and returns
// oauth.ErrInvalidGrant once it has.
func (s *Service) revokeGrant(ctx context.Context, code oauth.Code) error {
	if code.SessionID == (uuid.UUID{}) {
		return oauth.ErrInvalidGrant
	}
	err := s.Tx.Tx(ctx, func(ctx context.Context) error {
		// The session may be starting at this moment, under this lock.
		if err := s.lockUser(ctx, code.UserID); err != nil {
			return err
		}
		_, err := s.Sessions.End(ctx, code.UserID, code.SessionID, s.Clock.Now(), session.TokenReused)
		if errors.Is(err, session.ErrNotFound) {
			return nil
		}
		if err != nil {
			return err
		}
		return s.record(ctx, code.UserID, activity.TokenReused)
	})
	if err != nil {
		return err
	}
	return oauth.ErrInvalidGrant
}

// idToken claims of the user what the code's scopes asked for.
func idToken(a *app.App, u *user.User, of *session.Session, code oauth.Code) IDToken {
	t := IDToken{AppID: code.AppID, UserID: u.ID(), SessionID: of.ID(), Nonce: code.Nonce, AuthTime: code.AuthTime}
	if slices.Contains(code.Scopes, oauth.ScopeEmail) {
		t.Email, t.EmailVerified = u.Email().String(), u.EmailVerified()
	}
	if slices.Contains(code.Scopes, oauth.ScopeProfile) {
		t.Username, t.DisplayName, t.Picture = u.Username(), u.DisplayName(), a.URLOf(u.Picture())
	}
	if slices.Contains(code.Scopes, oauth.ScopePhone) {
		t.Phone, t.PhoneVerified = u.Phone(), u.PhoneVerified()
	}
	return t
}
