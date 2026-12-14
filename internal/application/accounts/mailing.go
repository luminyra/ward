package accounts

import (
	"context"
	"errors"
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
	// PasswordChangedMail confirms a password reset.
	PasswordChangedMail Template = "password_changed"
)

// Mail is one email to one user.
type Mail struct {
	Template Template
	To       string
	AppName  string
	// Link is the full URL with its token, for the templates that have one.
	Link string
	// LinkLifetime is how long Link works.
	LinkLifetime time.Duration
}

var tokenMail = map[user.Purpose]Template{
	user.VerifyEmail:   VerifyEmailMail,
	user.ResetPassword: ResetPasswordMail,
}

func pageFor(a *app.App, purpose user.Purpose) app.Link {
	if purpose == user.ResetPassword {
		return a.EmailLinks().ResetPassword
	}
	return a.EmailLinks().VerifyEmail
}

// sendToken issues a token for purpose and mails a link with it. It does
// nothing when the app has not set the page the link would open. Call it
// inside a transaction.
func (s *Service) sendToken(ctx context.Context, a *app.App, u *user.User, purpose user.Purpose) error {
	page := pageFor(a, purpose)
	if page == "" {
		return nil
	}
	t, plain := user.IssueLinkToken(u.ID(), purpose, s.Clock.Now())
	if err := s.Tokens.Replace(ctx, t); err != nil {
		return err
	}
	return s.Mailer.Send(ctx, Mail{
		Template: tokenMail[purpose], To: u.Email().String(), AppName: a.Name(),
		Link: page.With(plain), LinkLifetime: purpose.Lifetime(),
	})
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
	return s.Tx.Tx(ctx, func(ctx context.Context) error { return s.sendToken(ctx, a, u, purpose) })
}

// redeem takes a token and returns its user's ID after checking that it
// is valid for the app. Call it inside a transaction, so that a failure
// later on puts the token back.
func (s *Service) redeem(ctx context.Context, appID uuid.UUID, plain string, purpose user.Purpose) (uuid.UUID, error) {
	u, err := s.tokenUser(ctx, appID, plain, purpose, s.Tokens.Take)
	if err != nil {
		return uuid.UUID{}, err
	}
	return u.ID(), nil
}

// peek returns the user of a token valid for the app, as redeem would,
// but leaves the token usable.
func (s *Service) peek(ctx context.Context, appID uuid.UUID, plain string, purpose user.Purpose) (*user.User, error) {
	return s.tokenUser(ctx, appID, plain, purpose, s.Tokens.Find)
}

func (s *Service) tokenUser(ctx context.Context, appID uuid.UUID, plain string, purpose user.Purpose,
	find func(context.Context, token.Digest, user.Purpose) (*user.LinkToken, error)) (*user.User, error) {
	if plain == "" {
		return nil, user.ErrInvalidLinkToken
	}
	t, err := find(ctx, token.Hash(plain), purpose)
	if err != nil {
		return nil, err
	}
	if err := t.Redeem(s.Clock.Now()); err != nil {
		return nil, err
	}
	u, err := s.Users.Get(ctx, t.UserID())
	if err != nil {
		return nil, err
	}
	if u.AppID() != appID {
		return nil, user.ErrInvalidLinkToken
	}
	return u, nil
}
