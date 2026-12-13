package command

import (
	"context"
	"errors"
	"sync"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// PasswordHasher checks passwords against their stored encoding.
type PasswordHasher interface {
	Hash(ctx context.Context, password string) (string, error)
	// Verify reports whether password matches, and whether the encoding
	// uses outdated parameters and should be replaced.
	Verify(ctx context.Context, password, encoded string) (matched, rehash bool, err error)
}

// LoginCommand signs a user in to an app with an email address and
// password.
type LoginCommand struct {
	AppID    uuid.UUID
	Email    string
	Password string
}

// LoginHandler runs LoginCommand.
type LoginHandler struct {
	users    user.Repository
	sessions session.Repository
	hasher   PasswordHasher
	issuer   AccessTokenIssuer
	policy   session.Policy
	clock    clock.Clock

	// decoy is a hash to verify against when the address is unknown, so
	// that unknown addresses take as long as wrong passwords.
	decoy     string
	decoyErr  error
	decoyOnce sync.Once
}

// NewLoginHandler returns a LoginHandler.
func NewLoginHandler(users user.Repository, sessions session.Repository, hasher PasswordHasher,
	issuer AccessTokenIssuer, policy session.Policy, clock clock.Clock) *LoginHandler {
	return &LoginHandler{users: users, sessions: sessions, hasher: hasher, issuer: issuer, policy: policy, clock: clock}
}

// Handle fails with session.ErrInvalidCredentials for an unknown address,
// a wrong password and a disabled account alike. A malformed address is a
// validation error, which reveals nothing about accounts.
func (h *LoginHandler) Handle(ctx context.Context, cmd LoginCommand) (Tokens, error) {
	email, emailErr := user.ParseEmail(cmd.Email)
	if err := veto.All(emailErr, veto.Field("password", cmd.Password, veto.Required)); err != nil {
		return Tokens{}, err
	}
	u, err := h.users.FindByEmail(ctx, cmd.AppID, email)
	if errors.Is(err, user.ErrNotFound) {
		if err := h.verifyDecoy(ctx, cmd.Password); err != nil {
			return Tokens{}, err
		}
		return Tokens{}, session.ErrInvalidCredentials
	}
	if err != nil {
		return Tokens{}, err
	}
	matched, rehash, err := h.hasher.Verify(ctx, cmd.Password, u.PasswordHash())
	if err != nil {
		return Tokens{}, err
	}
	if !matched || !u.CanSignIn() {
		return Tokens{}, session.ErrInvalidCredentials
	}
	if rehash {
		if err := h.upgradeHash(ctx, u, cmd.Password); err != nil {
			return Tokens{}, err
		}
	}
	s, refresh := session.Start(uuid.NewV7(), cmd.AppID, u.ID(), h.clock.Now(), h.policy)
	if err := h.sessions.Add(ctx, s); err != nil {
		return Tokens{}, err
	}
	return tokens(ctx, h.issuer, s, u, refresh)
}

func (h *LoginHandler) verifyDecoy(ctx context.Context, password string) error {
	h.decoyOnce.Do(func() { h.decoy, h.decoyErr = h.hasher.Hash(ctx, "ward decoy password") })
	if h.decoyErr != nil {
		return h.decoyErr
	}
	_, _, err := h.hasher.Verify(ctx, password, h.decoy)
	return err
}

// upgradeHash stores the password under the hasher's current parameters.
func (h *LoginHandler) upgradeHash(ctx context.Context, u *user.User, password string) error {
	hash, err := h.hasher.Hash(ctx, password)
	if err != nil {
		return err
	}
	return h.users.Update(ctx, u.ID(), func(u *user.User) error { return u.ChangePassword(hash) })
}
