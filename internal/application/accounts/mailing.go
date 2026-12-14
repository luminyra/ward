package accounts

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/token"
)

// Template names an email ward sends to users.
type Template string

const (
	// VerifyEmailMail carries a link that confirms the address.
	VerifyEmailMail Template = "verify_email"
	// AccountExistsMail tells the owner of an address that someone tried
	// to register it again.
	AccountExistsMail Template = "account_exists"
	// ResetPasswordMail carries a link that sets a new password.
	ResetPasswordMail Template = "reset_password"
	// PasswordChangedMail confirms a new password.
	PasswordChangedMail Template = "password_changed"
	// ChangeEmailMail carries a link, to the new address, that moves the
	// account there.
	ChangeEmailMail Template = "change_email"
	// EmailChangeRequestedMail tells the current address that a move to
	// NewEmail was asked for.
	EmailChangeRequestedMail Template = "email_change_requested"
	// EmailChangedMail tells the former address that the account moved to
	// NewEmail.
	EmailChangedMail Template = "email_changed"
	// AccountDeletedMail confirms that a user deleted their account.
	AccountDeletedMail Template = "account_deleted"
)

// Mail is one email to one user.
type Mail struct {
	// AppID is the app the mail is from, whose template it may use.
	AppID    uuid.UUID
	Template Template
	To       string
	AppName  string
	// Link is the full URL with its token, for the templates that have one.
	Link string
	// LinkLifetime is how long Link works.
	LinkLifetime time.Duration
	// NewEmail is the address of the templates about an address change.
	NewEmail string
}

var tokenMail = map[user.Purpose]Template{
	user.VerifyEmail:   VerifyEmailMail,
	user.ResetPassword: ResetPasswordMail,
	user.ChangeEmail:   ChangeEmailMail,
}

func pageFor(a *app.App, purpose user.Purpose) app.Link {
	switch purpose {
	case user.ResetPassword:
		return a.EmailLinks().ResetPassword
	case user.ChangeEmail:
		return a.EmailLinks().ChangeEmail
	}
	return a.EmailLinks().VerifyEmail
}

// sendToken issues a token for purpose and mails a link with it. It does
// nothing when the app has not set the page the link would open. Call it
// inside a transaction that holds the user's lock.
func (s *Service) sendToken(ctx context.Context, a *app.App, u *user.User, purpose user.Purpose) error {
	if pageFor(a, purpose) == "" {
		return nil
	}
	t, plain := user.IssueLinkToken(u.ID(), purpose, s.Clock.Now())
	if err := s.Tokens.Replace(ctx, t); err != nil {
		return err
	}
	return s.Mailer.Send(ctx, linkMail(a, t, plain, u.Email()))
}

// linkMail is the mail that carries t's link to the address.
func linkMail(a *app.App, t *user.LinkToken, plain string, to user.Email) Mail {
	return Mail{
		Template: tokenMail[t.Purpose()], To: to.String(), AppID: a.ID(), AppName: a.Name(),
		Link: pageFor(a, t.Purpose()).With(plain), LinkLifetime: t.Purpose().Lifetime(),
	}
}

// lookupFloor is the least time mailUser takes for a well-formed address.
// Mailing a user takes a transaction that an unknown address does not, and
// waiting out the floor hides the difference.
const lookupFloor = 250 * time.Millisecond

// mailUser sends a token for purpose to the app's user with the address
// when want accepts the user. Unknown addresses succeed silently, and take
// as long.
func (s *Service) mailUser(ctx context.Context, appID uuid.UUID, address string,
	purpose user.Purpose, want func(*user.User) bool) error {
	email, err := user.ParseEmail(address)
	if err != nil {
		return err
	}
	if err := s.Throttle.Allow(ctx, appID, email); err != nil {
		return err
	}
	floor := time.After(lookupFloor)
	err = s.mailKnownUser(ctx, appID, email, purpose, want)
	select {
	case <-floor:
		return err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (s *Service) mailKnownUser(ctx context.Context, appID uuid.UUID, email user.Email,
	purpose user.Purpose, want func(*user.User) bool) error {
	u, err := s.Users.FindByEmail(ctx, appID, email)
	if errors.Is(err, user.ErrNotFound) {
		return nil
	}
	if err != nil || !want(u) {
		return err
	}
	a, err := s.Apps.Get(ctx, appID)
	if err != nil {
		return err
	}
	return s.Tx.Tx(ctx, func(ctx context.Context) error {
		// The account may have changed since it was looked up.
		current, err := s.Users.Lock(ctx, u.ID())
		if errors.Is(err, user.ErrNotFound) {
			return nil
		}
		if err != nil || !want(current) || !strings.EqualFold(current.Email().String(), email.String()) {
			return err
		}
		return s.sendToken(ctx, a, current, purpose)
	})
}

// redeem takes a token and returns it with its user, locked, after checking
// that it is valid for the app. Call it inside a transaction, so that a
// failure later on puts the token back.
func (s *Service) redeem(ctx context.Context, appID uuid.UUID, plain string, purpose user.Purpose) (*user.User, *user.LinkToken, error) {
	found, _, err := s.tokenUser(ctx, appID, plain, purpose, s.Tokens.Find)
	if err != nil {
		return nil, nil, err
	}
	// The user is locked before the token is taken; see Service.
	_, err = s.Users.Lock(ctx, found.ID())
	if errors.Is(err, user.ErrNotFound) {
		return nil, nil, user.ErrInvalidLinkToken
	}
	if err != nil {
		return nil, nil, err
	}
	return s.tokenUser(ctx, appID, plain, purpose, s.Tokens.Take)
}

// peek returns the user of a token valid for the app, as redeem would,
// but leaves the token usable.
func (s *Service) peek(ctx context.Context, appID uuid.UUID, plain string, purpose user.Purpose) (*user.User, error) {
	u, _, err := s.tokenUser(ctx, appID, plain, purpose, s.Tokens.Find)
	return u, err
}

func (s *Service) tokenUser(ctx context.Context, appID uuid.UUID, plain string, purpose user.Purpose,
	find func(context.Context, token.Digest, user.Purpose) (*user.LinkToken, error)) (*user.User, *user.LinkToken, error) {
	if plain == "" {
		return nil, nil, user.ErrInvalidLinkToken
	}
	t, err := find(ctx, token.Hash(plain), purpose)
	if err != nil {
		return nil, nil, err
	}
	if err := t.Redeem(s.Clock.Now()); err != nil {
		return nil, nil, err
	}
	u, err := s.Users.Get(ctx, t.UserID())
	if errors.Is(err, user.ErrNotFound) {
		return nil, nil, user.ErrInvalidLinkToken
	}
	if err != nil {
		return nil, nil, err
	}
	if u.AppID() != appID {
		return nil, nil, user.ErrInvalidLinkToken
	}
	return u, t, nil
}
