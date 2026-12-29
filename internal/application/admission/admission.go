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

// Invitations reserves a use in the app's own invitation namespace.
// Confirm and Release must be idempotent for the same reservation.
type Invitations interface {
	Reserve(ctx context.Context, appID, code, requestID string) (string, error)
	Confirm(ctx context.Context, appID, reservationID, userID string) error
	Release(ctx context.Context, appID, reservationID, userID string) error
}

type Accounts interface {
	Get(context.Context, uuid.UUID) (*user.User, error)
}

type Transactor interface {
	Tx(context.Context, func(context.Context) error) error
}

// Create wraps only a new account's writes. The user and reservation stay
// stable when the database retries a transaction. Never commit an account
// that Beacon has not admitted.
func Create(ctx context.Context, tx Transactor, users Accounts, invites Invitations, a *app.App, code string, userID uuid.UUID, write func(context.Context) error) error {
	switch a.Admission() {
	case app.Open:
		return tx.Tx(ctx, write)
	case app.InviteOnly:
	default:
		return ErrClosed
	}
	code = strings.TrimSpace(code)
	if code == "" {
		return ErrRequired
	}
	if len(code) > 256 {
		return ErrInvalid
	}
	if invites == nil {
		return ErrUnavailable
	}
	id := a.ID().String()
	reservation, err := invites.Reserve(ctx, id, code, userID.String())
	if err != nil {
		return err
	}
	if reservation == "" {
		return ErrUnavailable
	}
	confirmed := false
	err = tx.Tx(ctx, func(ctx context.Context) error {
		if err := write(ctx); err != nil {
			return err
		}
		err := invites.Confirm(ctx, id, reservation, userID.String())
		confirmed = confirmed || err == nil
		return err
	})
	if err != nil {
		// A disconnected request must not strand a pending reservation.
		cleanup, cancel := context.WithTimeout(context.WithoutCancel(ctx), 3*time.Second)
		defer cancel()
		// A failed COMMIT may have succeeded despite its lost reply.
		if confirmed {
			if _, check := users.Get(cleanup, userID); !errors.Is(check, user.ErrNotFound) {
				return err
			}
		}
		_ = invites.Release(cleanup, id, reservation, userID.String())
	}
	return err
}
