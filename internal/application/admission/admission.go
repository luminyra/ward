// Package admission applies the app's self-registration policy to account creation.
package admission

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
)

var (
	ErrClosed      = errors.New("registration closed")
	ErrRequired    = errors.New("invitation required")
	ErrInvalid     = errors.New("invitation invalid")
	ErrUnavailable = errors.New("invitation service unavailable")
)

// Invitations spends the invitations of an app, each app's in a namespace of
// its own. A reservation is held for one user ID: Redeem and Release must name
// the ID it was made with.
type Invitations interface {
	// Reserve holds a use of the code for the account userID, which does not
	// exist yet. holder says who signs up, and stays the same when they try
	// again: they get back a hold whose reply was lost, and nobody else does.
	Reserve(ctx context.Context, appID, code, holder, userID string) (string, error)
	// Redeem stages the confirmation of the reservation in the transaction of
	// ctx. Once that commits, it is delivered until the answer is definite.
	Redeem(ctx context.Context, appID, reservationID, userID string) error
	// Release gives a reservation up whose account does not exist. The ID is
	// empty when the reply to Reserve was lost.
	Release(ctx context.Context, appID, reservationID, userID string) error
}

type Transactor interface {
	Tx(context.Context, func(context.Context) error) error
}

// SignUp is a new account that is about to be made in App.
type SignUp struct {
	App    *app.App
	Code   string
	UserID uuid.UUID
	// Holder names who signs up, by what no two accounts of a pool share, such
	// as their address: see Invitations.Reserve.
	Holder string
}

// Create runs write, which makes the account, in a transaction, if the app's
// policy admits it. An invitation is reserved before the transaction and
// confirmed after it, so that no connection waits for the invitation service:
//
//   - The record that confirms the use commits with the account, or not at all.
//   - Without the account, the use is released, and a release that is lost
//     leaves a hold that lapses by itself.
//   - A COMMIT without a reply may have succeeded, or may yet, so its use is
//     never released. Whoever signs up again as the same holder shares it.
func Create(ctx context.Context, tx Transactor, invites Invitations, s SignUp, write func(context.Context) error) error {
	switch s.App.Admission() {
	case app.Open:
		return tx.Tx(ctx, write)
	case app.InviteOnly:
	default:
		return ErrClosed
	}
	code := strings.TrimSpace(s.Code)
	if code == "" {
		return ErrRequired
	}
	if len(code) > 256 {
		return ErrInvalid
	}
	if invites == nil {
		return ErrUnavailable
	}
	id, userID := s.App.ID().String(), s.UserID.String()
	release := func(reservation string) {
		// A disconnected request must not strand a reservation.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		_ = invites.Release(cleanup, id, reservation, userID)
	}
	reservation, err := invites.Reserve(ctx, id, code, s.Holder, userID)
	if err == nil && reservation == "" {
		err = ErrUnavailable
	}
	if errors.Is(err, ErrUnavailable) {
		release("")
	}
	if err != nil {
		return err
	}
	written := false
	err = tx.Tx(ctx, func(ctx context.Context) error {
		written = false // This may be another try, after one that surely failed.
		if err := write(ctx); err != nil {
			return err
		}
		if err := invites.Redeem(ctx, id, reservation, userID); err != nil {
			return err
		}
		written = true
		return nil
	})
	if err != nil && !written {
		release(reservation)
	}
	return err
}

// Holder names whoever has the identifier.
func Holder(id user.Identifier) string { return string(id.Kind()) + ":" + id.Key() }
