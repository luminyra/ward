// Package accounts holds the use cases for the accounts of end users: signing
// up, proving an address and replacing a password.
package accounts

import (
	"context"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// Service is what an app's end users do with their accounts. All fields are
// required.
type Service struct {
	Users    user.Repository
	Apps     app.Repository
	Tokens   user.LinkTokenRepository
	Sessions Sessions
	Hasher   PasswordHasher
	Mailer   Mailer
	Throttle Throttle
	Tx       Transactor
	Clock    clock.Clock
}

// PasswordHasher turns a password that meets the policy into a stored hash.
type PasswordHasher interface {
	Hash(ctx context.Context, password string) (string, error)
}

// Sessions ends the sessions of a user whose password changed.
type Sessions interface {
	EndAllOfUser(ctx context.Context, userID uuid.UUID, now time.Time) error
}

// Mailer queues mail. Inside a Transactor's transaction the mail is sent
// only if the transaction commits.
type Mailer interface {
	Send(ctx context.Context, m Mail) error
}

// Throttle refuses a call when its account has had too many.
type Throttle interface {
	Allow(ctx context.Context, appID uuid.UUID, email user.Email) error
}

// Transactor runs fn in one transaction: everything fn stores, and every
// mail it sends, happens or none of it does. *cask.DB implements it.
type Transactor interface {
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
}
