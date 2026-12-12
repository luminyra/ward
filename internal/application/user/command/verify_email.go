package command

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/internal/pkg/token"
)

// VerifyEmailCommand confirms an address with the token from a
// verification link.
type VerifyEmailCommand struct {
	AppID uuid.UUID
	Token string
}

type VerifyEmailHandler struct {
	Mailing
	users user.Repository
}

func NewVerifyEmailHandler(users user.Repository, m Mailing) *VerifyEmailHandler {
	return &VerifyEmailHandler{Mailing: m, users: users}
}

// Handle fails with user.ErrInvalidToken for an unknown, used or expired
// token, or one from another app.
func (h *VerifyEmailHandler) Handle(ctx context.Context, cmd VerifyEmailCommand) (struct{}, error) {
	return struct{}{}, h.Tx.InTx(ctx, func(ctx context.Context) error {
		id, err := h.redeem(ctx, h.users, cmd.AppID, cmd.Token, user.VerifyEmail)
		if err != nil {
			return err
		}
		return h.users.Update(ctx, id, func(u *user.User) error {
			u.VerifyEmail(h.Clock.Now())
			return nil
		})
	})
}

// redeem takes a token and returns its user's ID after checking that it
// is valid for the app. Call it inside a transaction, so that a failure
// later on puts the token back.
func (m Mailing) redeem(ctx context.Context, users user.Repository, appID uuid.UUID, plain string, purpose user.Purpose) (uuid.UUID, error) {
	if plain == "" {
		return uuid.UUID{}, user.ErrInvalidToken
	}
	t, err := m.Tokens.Take(ctx, token.Hash(plain), purpose)
	if err != nil {
		return uuid.UUID{}, err
	}
	if err := t.Redeem(m.Clock.Now()); err != nil {
		return uuid.UUID{}, err
	}
	u, err := users.Get(ctx, t.UserID())
	if err != nil {
		return uuid.UUID{}, err
	}
	if u.AppID() != appID {
		return uuid.UUID{}, user.ErrInvalidToken
	}
	return u.ID(), nil
}
