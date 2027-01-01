package accounts

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/application/proof"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// MailedLink is what came back from the page that a mailed link opened. The
// token shows that whoever has it reads the mailbox, and the password or the
// session that the account is theirs too.
type MailedLink struct {
	AppID uuid.UUID
	Token string
	// Password is the account's.
	Password string
	// SignedInAs is the user whose open session the link was followed in,
	// zero for none.
	SignedInAs uuid.UUID
}

// EmailVerification verifies the address of an account.
type EmailVerification struct {
	MailedLink
	// Discard says that the account's password is not the caller's: whatever
	// signs in to the account goes, and no password is asked for.
	Discard bool
}

// VerifyEmail confirms an address with the token from a verification link.
// Anyone can sign up with an address that is not theirs, so an account with a
// password takes that too, or a session of the account: its maker would
// otherwise share it with the owner of the address. The owner who did not make
// it takes it over with Discard, as proof.Taker does, unless the account has
// proven something else, which may make the address the mistake.
//
// It fails with user.ErrInvalidLinkToken for an unknown, used or expired
// token, or one from an app of another pool, and with a validation error or
// user.ErrWrongPassword without the password, both of which leave the token
// usable.
func (s *Service) VerifyEmail(ctx context.Context, v EmailVerification) error {
	a, err := s.Apps.Get(ctx, v.AppID)
	if err != nil {
		return err
	}
	u, err := s.peek(ctx, a, v.Token, user.VerifyEmail)
	if err != nil {
		return err
	}
	take := v.Discard && u.Claimable()
	if u.EmailUnproven() && u.HasPassword() && !take {
		if err := s.owned(ctx, a, u, v.MailedLink); err != nil {
			return err
		}
	}
	return s.Tx.Tx(ctx, func(ctx context.Context) error {
		current, _, err := s.redeem(ctx, a, v.Token, user.VerifyEmail)
		if err != nil || !current.EmailUnproven() {
			return err
		}
		// The account may have changed since it was looked at.
		if take && !current.Claimable() || !take && current.PasswordHash() != u.PasswordHash() {
			return user.ErrWrongPassword
		}
		if take {
			_, err := proof.Taker{
				Users: s.Users, Factors: s.Factors, Passkeys: s.Passkeys, Identities: s.Identities,
				Sessions: s.Sessions, Links: s.Tokens, Events: s.Events, Clock: s.Clock,
			}.Take(ctx, current, current.Email().Identifier())
			return err
		}
		err = s.Users.Update(ctx, current.ID(), func(u *user.User) error {
			u.VerifyEmail(s.Clock.Now())
			return nil
		})
		if err != nil {
			return err
		}
		return s.record(ctx, current.ID(), activity.EmailVerified)
	})
}

// owned checks that whoever followed the link is the user of the account: by
// their session, or by the password if there is one.
func (s *Service) owned(ctx context.Context, a *app.App, u *user.User, l MailedLink) error {
	if l.SignedInAs == u.ID() {
		return nil
	}
	if !u.HasPassword() {
		return session.ErrReauthenticate
	}
	if err := passwordGiven(u, "password", l.Password); err != nil {
		return err
	}
	return s.checkPassword(ctx, a, u, l.Password)
}
