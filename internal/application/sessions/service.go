// Package sessions holds the use cases that start, refresh, check and end
// sessions.
package sessions

import (
	"context"
	"sync"
	"uuid"

	"github.com/luminyra/ward/internal/application/admission"
	"github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/devicelogin"
	"github.com/luminyra/ward/internal/domain/factor"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/oauth"
	"github.com/luminyra/ward/internal/domain/passkey"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// Service signs end users in and out. All exported fields are required.
type Service struct {
	Invitations admission.Invitations
	Users       user.Repository
	Apps        Apps
	Sessions    session.Repository
	Pushes      session.PushRepository
	Hasher      PasswordHasher
	Issuer      AccessTokenIssuer
	Verifier    AccessTokenVerifier
	// IDs signs the ID tokens of OpenID Connect, and Codes of authorization
	// wait in AuthCodes to be traded.
	IDs       IDTokenIssuer
	AuthCodes oauth.Repository
	// Resources are those that registered clients sign in to. None of their
	// codes and sessions work for another, and none at all without any.
	Resources oauth.Resources
	// Origin is ward's own, such as https://auth.example.com, where its
	// login page uses passkeys.
	Origin string
	Events activity.Repository
	// Roles is what users may be, which their tokens say.
	Roles Roles
	// Codes sends and checks one-time codes, and Links are the mailed links
	// of users, voided when a password goes.
	Codes Codes
	Links LinkTokens
	// Factors are the second factors of users, Pending the sign-ins that
	// wait for one, and Guesses limits the entries of them.
	Factors factor.Repository
	Pending factor.PendingRepository
	Guesses FactorGuesses
	// Passkeys are those of users, and PasskeyChallenges what their devices
	// are asked to sign.
	Passkeys          passkey.Repository
	PasskeyChallenges passkey.ChallengeRepository
	// DeviceLogins are the sign-ins that wait for an approval on another
	// device, and DeviceThrottle limits how many begin.
	DeviceLogins   devicelogin.Repository
	DeviceThrottle DeviceThrottle
	// Identities link users to the providers they sign in with.
	Identities identity.Repository
	Throttle   Throttle
	Tx         Transactor
	// Policy holds for the apps that set no times of their own; see policyOf.
	Policy session.Policy
	Clock  clock.Clock

	// decoy is a hash to verify against when the address is unknown, so
	// that unknown addresses take as long as wrong passwords. It is made
	// on first use; a failure, such as a request that gave up, is not kept.
	decoy   string
	decoyMu sync.Mutex
}

// PasswordHasher checks passwords against their stored encoding.
type PasswordHasher interface {
	Hash(ctx context.Context, password string) (string, error)
	// Verify reports whether password matches, and whether the encoding
	// uses outdated parameters and should be replaced.
	Verify(ctx context.Context, password, encoded string) (matched, rehash bool, err error)
}

// Apps finds the app a sign-in is to, for its pool and login policy.
type Apps interface {
	// Get fails with app.ErrNotFound for an unknown app.
	Get(ctx context.Context, id uuid.UUID) (*app.App, error)
}

// Codes sends and checks one-time codes; see codes.Service.
type Codes interface {
	Send(ctx context.Context, r codes.Request) (codes.Sent, error)
	Check(ctx context.Context, a *app.App, id string, purpose challenge.Purpose, code string) (*challenge.Challenge, error)
}

// LinkTokens voids the links mailed to a user, and keeps the token that
// replaces a temporary password.
type LinkTokens interface {
	Replace(ctx context.Context, t *user.LinkToken) error
	DeleteAllOfUser(ctx context.Context, userID uuid.UUID) error
}

// Throttle refuses a call when its account has had too many.
type Throttle interface {
	Allow(ctx context.Context, a *app.App, id user.Identifier) error
}

// Transactor runs fn in one transaction, which the repositories join through
// fn's context. *cask.DB implements it.
type Transactor interface {
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
}

// record stores that kind happened to the user.
func (s *Service) record(ctx context.Context, userID uuid.UUID, kind activity.Kind) error {
	return s.Events.Add(ctx, activity.NewEvent(ctx, userID, kind, s.Clock.Now()))
}

// policyOf bounds how long the sessions of the app last.
func (s *Service) policyOf(a *app.App) session.Policy { return s.Policy.For(a.SessionTimes()) }
