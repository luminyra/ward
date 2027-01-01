// Package accounts holds the use cases for the accounts of end users: what
// users do with their own, in Service, and what the operator does with
// anyone's, in Operator.
package accounts

import (
	"context"
	"errors"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/admission"
	"github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/factor"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/passkey"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// Service is what an app's end users do with their accounts. All fields but
// Admins are required.
//
// Whatever changes a user's one-time tokens locks the user first, so that
// such changes apply one after another.
type Service struct {
	Invitations admission.Invitations
	Users       user.Repository
	Apps        app.Repository
	Tokens      user.LinkTokenRepository
	Sessions    Sessions
	Hasher      PasswordHasher
	Mailer      Mailer
	// Pages, if set, serves the links of apps that sign in on ward's login
	// page and have no page of their own.
	Pages Pages
	// Codes sends and checks the codes that prove a phone number.
	Codes Codes
	// Factors are the second factors of users.
	Factors factor.Repository
	Pending PendingSignIns
	// Passkeys are those of users, and PasskeyChallenges what their devices
	// are asked to sign.
	Passkeys          passkey.Repository
	PasskeyChallenges passkey.ChallengeRepository
	// Identities link users to the providers they sign in with.
	Identities identity.Repository
	Events     activity.Repository
	Breaches   Breaches
	// Throttle limits the mail sent to an address, and Guesses how often a
	// signed-in user's password may be tried, together with sign-ins.
	Throttle Throttle
	Guesses  Throttle
	Tx       Transactor
	Clock    clock.Clock
	// Admins refuses to take ward's last administrator away; nil lets it.
	Admins Administrators
}

// PasswordHasher turns a password that meets the policy into a stored hash.
type PasswordHasher interface {
	Hash(ctx context.Context, password string) (string, error)
	// Verify reports whether password matches the encoding.
	Verify(ctx context.Context, password, encoded string) (matched, rehash bool, err error)
}

// Breaches knows the passwords that data breaches have exposed.
type Breaches interface {
	// Breached reports whether password is one of them, and false when that
	// cannot be told.
	Breached(ctx context.Context, password string) bool
}

// Sessions reads the session a signed-in user acts through, and ends the
// sessions of a user whose credentials changed.
type Sessions interface {
	// Get fails with session.ErrNotFound for an unknown session.
	Get(ctx context.Context, id uuid.UUID) (*session.Session, error)
	// EndAllOfUser ends for the reason every open session of the user but
	// keep, which may be zero, and returns them.
	EndAllOfUser(ctx context.Context, userID, keep uuid.UUID, now time.Time, reason session.EndReason) ([]*session.Session, error)
	// EndAllOfDeleted ends every session not yet ended of a user who is
	// about to be deleted, and returns them.
	EndAllOfDeleted(ctx context.Context, userID uuid.UUID, now time.Time) ([]*session.Session, error)
}

// PendingSignIns forgets sign-ins that wait for a second factor; see
// factor.PendingRepository.
type PendingSignIns interface {
	DeleteAllOfUser(ctx context.Context, userID uuid.UUID) error
}

// Mailer queues mail. Inside a Transactor's transaction the mail is sent
// only if the transaction commits.
type Mailer interface {
	Send(ctx context.Context, m Mail) error
}

// Throttle refuses a call when its account has had too many.
type Throttle interface {
	// Allow counts a call on the account of the app's pool, by the pool's rates.
	Allow(ctx context.Context, a *app.App, id user.Identifier) error
}

// Codes sends and checks one-time codes; see codes.Service.
type Codes interface {
	Send(ctx context.Context, r codes.Request) (codes.Sent, error)
	Check(ctx context.Context, a *app.App, id string, purpose challenge.Purpose, code string) (*challenge.Challenge, error)
	NotifyPhoneChanged(ctx context.Context, a *app.App, former user.Identifier) error
}

// Transactor runs fn in one transaction: everything fn stores, and every
// mail it sends, happens or none of it does. *cask.DB implements it.
type Transactor interface {
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
}

// newPassword checks a password about to be set, against the app's policy and
// then against known breaches. Its violations name field, which is what the
// request calls the password.
func (s *Service) newPassword(ctx context.Context, a *app.App, field, plain string, identifiers ...user.Identifier) (user.Password, error) {
	return newPassword(ctx, s.Breaches, a.PasswordPolicy(), field, plain, identifiers...)
}

func newPassword(ctx context.Context, known Breaches, policy user.PasswordPolicy, field, plain string, identifiers ...user.Identifier) (user.Password, error) {
	password, err := user.NewPassword(policy, plain, identifiers...)
	if err != nil {
		return password, under(field, err)
	}
	unexposed := veto.NewRule("BREACHED", "has appeared in a data breach; choose another", func(plain string) bool {
		return policy.AllowBreached || !known.Breached(ctx, plain)
	})
	return password, veto.Field(field, plain, unexposed)
}

// under names the violations of err field, as the request calls what they
// are about.
func under(field string, err error) error {
	if invalid, ok := errors.AsType[*veto.Error](err); ok {
		for i := range invalid.Violations {
			invalid.Violations[i].Field = field
		}
	}
	return err
}

// record stores that kind happened to the user.
func (s *Service) record(ctx context.Context, userID uuid.UUID, kind activity.Kind) error {
	return s.Events.Add(ctx, activity.NewEvent(ctx, userID, kind, s.Clock.Now()))
}

// identifiers are those of the user, which a password must differ from.
func identifiers(u *user.User) []user.Identifier {
	claims := u.Claims()
	ids := make([]user.Identifier, len(claims))
	for i, c := range claims {
		ids[i] = c.Identifier
	}
	return ids
}
