package accounts

import (
	"context"
	"errors"
	"strings"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// EmailChange moves a signed-in user's account to another address.
type EmailChange struct {
	NewEmail string
	Password string
}

// ChangeEmail mails a confirmation link to the new address and a notice to
// the current one; ConfirmEmailChange then moves the account. An account
// without an address gets its first one so. It fails with
// app.ErrNoEmailChange when the app has no page for the link, and with
// user.ErrWrongPassword. A new address that has an account is answered the
// same way, and its owner is told instead.
func (s *Service) ChangeEmail(ctx context.Context, who session.Identity, c EmailChange) error {
	u, err := s.Users.Get(ctx, who.UserID)
	if err != nil {
		return err
	}
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return err
	}
	if s.pageFor(a, user.ChangeEmail) == "" {
		return app.ErrNoEmailChange
	}
	email, emailErr := user.ParseEmail(c.NewEmail)
	if emailErr == nil {
		emailErr = veto.Field("new_email", email.String(), veto.NewRule("UNCHANGED", "must differ from the current address",
			func(address string) bool { return !strings.EqualFold(address, u.Email().String()) }),
			user.NotPassword(c.Password))
	}
	if err := veto.All(under("new_email", emailErr), passwordGiven(u, "password", c.Password)); err != nil {
		return err
	}
	if err := s.Throttle.Allow(ctx, a.PoolID(), email.Identifier()); err != nil {
		return err
	}
	if err := s.confirm(ctx, who, u, c.Password); err != nil {
		return err
	}
	return s.confirmed(ctx, who, u, func(ctx context.Context, current *user.User) error {
		_, err := s.Users.Find(ctx, a.PoolID(), email.Identifier())
		taken := err == nil
		if !taken && !errors.Is(err, user.ErrNotFound) {
			return err
		}
		// The token replaces the user's earlier one even when its link is
		// not sent: an earlier link that kept working would tell that the
		// new address has an account.
		t, plain := user.IssueEmailChangeToken(current.ID(), email, s.Clock.Now())
		if err := s.Tokens.Replace(ctx, t); err != nil {
			return err
		}
		mail := notice(a, AccountExistsMail, email)
		if !taken {
			mail = s.linkMail(a, t, plain, email)
		}
		if err := s.Mailer.Send(ctx, mail); err != nil {
			return err
		}
		if err := s.record(ctx, current.ID(), activity.EmailChangeRequested); err != nil {
			return err
		}
		if current.Email().IsZero() {
			return nil
		}
		warning := notice(a, EmailChangeRequestedMail, current.Email())
		warning.NewEmail = email.String()
		return s.Mailer.Send(ctx, warning)
	})
}

// ConfirmEmailChange moves the account to the address whose mailed link
// carried the token, which proves the address, voids the user's other links
// and tells the former address. Only the user who asked for the change
// finishes it: the owner of the address may be someone else, who would then
// sign in to an account that is not theirs. The link's password or session
// shows who it is. An account without a password takes the session, and fails
// with session.ErrReauthenticate without it.
//
// It fails with user.ErrInvalidLinkToken for a token that is not valid, whose
// account is disabled, or whose address another account has taken meanwhile,
// and with a validation error or user.ErrWrongPassword without the password,
// both of which leave the token usable.
func (s *Service) ConfirmEmailChange(ctx context.Context, l MailedLink) error {
	a, err := s.Apps.Get(ctx, l.AppID)
	if err != nil {
		return err
	}
	asked, err := s.peek(ctx, a, l.Token, user.ChangeEmail)
	if err != nil {
		return err
	}
	if !asked.CanSignIn() {
		return user.ErrInvalidLinkToken
	}
	if err := s.owned(ctx, asked, l); err != nil {
		return err
	}
	err = s.Tx.Tx(ctx, func(ctx context.Context) error {
		u, t, err := s.redeem(ctx, a, l.Token, user.ChangeEmail)
		if err != nil {
			return err
		}
		// The account may have changed since it was looked at.
		if !u.CanSignIn() {
			return user.ErrInvalidLinkToken
		}
		if u.PasswordHash() != asked.PasswordHash() {
			return user.ErrWrongPassword
		}
		former := u.Email()
		err = s.Users.Update(ctx, u.ID(), func(u *user.User) error {
			u.ChangeEmail(t.NewEmail(), s.Clock.Now())
			return nil
		})
		if err != nil {
			return err
		}
		if err := s.Tokens.DeleteAllOfUser(ctx, u.ID()); err != nil {
			return err
		}
		if err := s.record(ctx, u.ID(), activity.EmailChanged); err != nil {
			return err
		}
		if former.IsZero() {
			return nil
		}
		moved := notice(a, EmailChangedMail, former)
		moved.NewEmail = t.NewEmail().String()
		return s.Mailer.Send(ctx, moved)
	})
	if errors.Is(err, user.ErrEmailTaken) {
		return user.ErrInvalidLinkToken
	}
	return err
}

// ConfirmOwnEmailChange is ConfirmEmailChange for a signed-in user, whose
// session stands for the password. The link of another account is not valid.
func (s *Service) ConfirmOwnEmailChange(ctx context.Context, who session.Identity, token string) error {
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return err
	}
	u, err := s.peek(ctx, a, token, user.ChangeEmail)
	if err != nil {
		return err
	}
	if u.ID() != who.UserID {
		return user.ErrInvalidLinkToken
	}
	return s.ConfirmEmailChange(ctx, MailedLink{AppID: who.AppID, Token: token, SignedInAs: who.UserID})
}
