// Package command holds the state-changing use cases for users.
package command

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/user"
)

// PasswordHasher turns a password that meets the policy into a stored hash.
type PasswordHasher interface {
	Hash(ctx context.Context, password string) (string, error)
}

// RegisterCommand signs up an end user in an app.
type RegisterCommand struct {
	AppID       uuid.UUID
	Email       string
	Password    string
	DisplayName string
}

// RegisterHandler runs RegisterCommand.
type RegisterHandler struct {
	Mailing
	users  user.Repository
	hasher PasswordHasher
}

// NewRegisterHandler returns a RegisterHandler.
func NewRegisterHandler(users user.Repository, hasher PasswordHasher, m Mailing) *RegisterHandler {
	return &RegisterHandler{Mailing: m, users: users, hasher: hasher}
}

// Handle reports every invalid field at once, then hashes the password,
// stores the user and mails a verification link. A duplicate address
// succeeds the same way after the same hashing work, and its owner gets a
// notice instead, so that neither the response nor its timing reveals
// which addresses are registered.
func (h *RegisterHandler) Handle(ctx context.Context, cmd RegisterCommand) error {
	email, emailErr := user.ParseEmail(cmd.Email)
	password, passwordErr := user.NewPassword(cmd.Password, email)
	if err := veto.All(emailErr, passwordErr); err != nil {
		return err
	}
	hash, err := h.hasher.Hash(ctx, password.Plain())
	if err != nil {
		return err
	}
	a, err := h.apps.Get(ctx, cmd.AppID)
	if err != nil {
		return err
	}
	err = h.transactor.Tx(ctx, func(ctx context.Context) error {
		u, err := user.Register(uuid.NewV7(), cmd.AppID, email, cmd.DisplayName, hash, h.clock.Now())
		if err != nil {
			return err
		}
		if err := h.users.Add(ctx, u); err != nil {
			return err
		}
		return h.sendToken(ctx, a, u, user.VerifyEmail)
	})
	if errors.Is(err, user.ErrEmailTaken) {
		err = h.mailer.Send(ctx, Mail{Template: AccountExistsMail, To: email.String(), AppName: a.Name()})
	}
	return err
}
