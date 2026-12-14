package accounts

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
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
	// VerificationCodeMail carries a one-time code.
	VerificationCodeMail Template = "verification_code"
	// PhoneChangedMail tells the address that the account's phone number
	// changed, or that it got one.
	PhoneChangedMail Template = "phone_changed"
	// TwoFactorEnabledMail and TwoFactorDisabledMail tell the address that
	// the account gained or lost its second factor.
	TwoFactorEnabledMail  Template = "two_factor_enabled"
	TwoFactorDisabledMail Template = "two_factor_disabled"
	PasskeyAddedMail      Template = "passkey_added"
	PasskeyRemovedMail    Template = "passkey_removed"
	// IdentityLinkedMail and IdentityRemovedMail tell the address that the
	// account gained or lost a provider that signs in to it.
	IdentityLinkedMail  Template = "identity_linked"
	IdentityRemovedMail Template = "identity_removed"
)

// languageKey is the context key of WithLanguage.
type languageKey struct{}

// WithLanguage returns a context whose mail is written in the language, a
// BCP 47 tag such as zh-CN.
func WithLanguage(ctx context.Context, language string) context.Context {
	return context.WithValue(ctx, languageKey{}, language)
}

// LanguageFrom returns the language of WithLanguage, or "".
func LanguageFrom(ctx context.Context) string {
	language, _ := ctx.Value(languageKey{}).(string)
	return language
}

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
	// Code is the one-time code of the templates that have one, and
	// CodeLifetime how long it works.
	Code         string
	CodeLifetime time.Duration
}

var tokenMail = map[user.Purpose]Template{
	user.VerifyEmail:   VerifyEmailMail,
	user.ResetPassword: ResetPasswordMail,
	user.ChangeEmail:   ChangeEmailMail,
}

// Pages gives ward's own page for the links of an app's emails of the
// purpose.
type Pages func(appID uuid.UUID, purpose user.Purpose) app.Link

// pageFor returns the page that the links of the purpose open: the app's, or
// else ward's for an app that signs in on ward's login page. It is empty when
// there is neither.
func (s *Service) pageFor(a *app.App, purpose user.Purpose) app.Link {
	var page app.Link
	switch purpose {
	case user.ResetPassword:
		page = a.EmailLinks().ResetPassword
	case user.ChangeEmail:
		page = a.EmailLinks().ChangeEmail
	default:
		page = a.EmailLinks().VerifyEmail
	}
	if page == "" && s.Pages != nil && len(a.Redirects().URIs) > 0 {
		page = s.Pages(a.ID(), purpose)
	}
	return page
}

// sendToken issues a token for purpose and mails a link with it. It does
// nothing for a user without an address, and when there is no page for the
// link to open. Call it inside a transaction that holds the
// user's lock.
func (s *Service) sendToken(ctx context.Context, a *app.App, u *user.User, purpose user.Purpose) error {
	if u.Email().IsZero() || s.pageFor(a, purpose) == "" {
		return nil
	}
	t, plain := user.IssueLinkToken(u.ID(), purpose, s.Clock.Now())
	if err := s.Tokens.Replace(ctx, t); err != nil {
		return err
	}
	return s.Mailer.Send(ctx, s.linkMail(a, t, plain, u.Email()))
}

// notice is a mail from the app to the address.
func notice(a *app.App, template Template, to user.Email) Mail {
	return Mail{Template: template, To: to.String(), AppID: a.ID(), AppName: a.Name()}
}

// notify mails a notice from the app to the address, if there is one.
func (s *Service) notify(ctx context.Context, a *app.App, template Template, to user.Email) error {
	if to.IsZero() {
		return nil
	}
	return s.Mailer.Send(ctx, notice(a, template, to))
}

// emailOf is the address that id is, if it is one.
func emailOf(id user.Identifier) user.Email {
	if id.Kind() != user.EmailKind {
		return user.Email{}
	}
	return user.RestoreEmail(id.String())
}

// linkMail is the mail that carries t's link to the address.
func (s *Service) linkMail(a *app.App, t *user.LinkToken, plain string, to user.Email) Mail {
	m := notice(a, tokenMail[t.Purpose()], to)
	m.Link, m.LinkLifetime = s.pageFor(a, t.Purpose()).With(plain), t.Purpose().Lifetime()
	return m
}

// lookupFloor is the least time mailUser takes for a well-formed address.
// Mailing a user takes a transaction that an unknown address does not, and
// waiting out the floor hides the difference.
const lookupFloor = 250 * time.Millisecond

// mailUser sends a token for purpose to the user of the app's pool with the
// address when want accepts the user. Unknown addresses succeed silently, and
// take as long.
func (s *Service) mailUser(ctx context.Context, appID uuid.UUID, address string,
	purpose user.Purpose, want func(*user.User) bool) error {
	email, err := user.ParseEmail(address)
	if err != nil {
		return err
	}
	a, err := s.Apps.Get(ctx, appID)
	if err != nil {
		return err
	}
	if err := s.Throttle.Allow(ctx, a.PoolID(), email.Identifier()); err != nil {
		return err
	}
	wait := seal.TimingFloor(lookupFloor)
	err = s.mailKnownUser(ctx, a, email, purpose, want)
	if cut := wait(ctx); cut != nil {
		return cut
	}
	return err
}

func (s *Service) mailKnownUser(ctx context.Context, a *app.App, email user.Email,
	purpose user.Purpose, want func(*user.User) bool) error {
	u, err := s.Users.Find(ctx, a.PoolID(), email.Identifier())
	if errors.Is(err, user.ErrNotFound) {
		return nil
	}
	if err != nil || !want(u) {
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
func (s *Service) redeem(ctx context.Context, a *app.App, plain string, purpose user.Purpose) (*user.User, *user.LinkToken, error) {
	found, err := s.peek(ctx, a, plain, purpose)
	if err != nil {
		return nil, nil, err
	}
	// The user is locked before the token is taken; see Service.
	u, err := s.Users.Lock(ctx, found.ID())
	if errors.Is(err, user.ErrNotFound) {
		return nil, nil, user.ErrInvalidLinkToken
	}
	if err != nil {
		return nil, nil, err
	}
	t, err := s.Tokens.Take(ctx, seal.HashOpaqueToken(plain), purpose)
	if err != nil {
		return nil, nil, err
	}
	return u, t, t.Redeem(s.Clock.Now())
}

// peek returns the user of a token valid for the app, as redeem would,
// but leaves the token usable. A token is valid for every app of the user's
// pool.
func (s *Service) peek(ctx context.Context, a *app.App, plain string, purpose user.Purpose) (*user.User, error) {
	if plain == "" {
		return nil, user.ErrInvalidLinkToken
	}
	t, err := s.Tokens.Find(ctx, seal.HashOpaqueToken(plain), purpose)
	if err != nil {
		return nil, err
	}
	if err := t.Redeem(s.Clock.Now()); err != nil {
		return nil, err
	}
	u, err := s.Users.Get(ctx, t.UserID())
	if errors.Is(err, user.ErrNotFound) || (err == nil && u.PoolID() != a.PoolID()) {
		return nil, user.ErrInvalidLinkToken
	}
	if err != nil {
		return nil, err
	}
	return u, nil
}
