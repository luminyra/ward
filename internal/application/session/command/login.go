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

// Transactor runs fn in one transaction, which the repositories join through
// fn's context. *cask.DB implements it.
type Transactor interface {
	Tx(ctx context.Context, fn func(ctx context.Context) error) error
}

// errPasswordChanged means that the stored hash changed while the password
// was checked against it.
var errPasswordChanged = errors.New("password changed during sign-in")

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
	users      user.Repository
	sessions   session.Repository
	hasher     PasswordHasher
	issuer     AccessTokenIssuer
	transactor Transactor
	policy     session.Policy
	clock      clock.Clock

	// decoy is a hash to verify against when the address is unknown, so
	// that unknown addresses take as long as wrong passwords. It is made
	// on first use; a failure, such as a request that gave up, is not kept.
	decoy   string
	decoyMu sync.Mutex
}

// NewLoginHandler returns a LoginHandler.
func NewLoginHandler(users user.Repository, sessions session.Repository, hasher PasswordHasher,
	issuer AccessTokenIssuer, transactor Transactor, policy session.Policy, clock clock.Clock) *LoginHandler {
	return &LoginHandler{
		users: users, sessions: sessions, hasher: hasher, issuer: issuer,
		transactor: transactor, policy: policy, clock: clock,
	}
}

// Handle fails with session.ErrInvalidCredentials for an unknown address,
// a wrong password and a disabled account alike. A malformed address is a
// validation error, which reveals nothing about accounts.
func (h *LoginHandler) Handle(ctx context.Context, cmd LoginCommand) (Tokens, error) {
	email, emailErr := user.ParseEmail(cmd.Email)
	if err := veto.All(emailErr, veto.Field("password", cmd.Password, veto.Required)); err != nil {
		return Tokens{}, err
	}
	// A hash that changes under the check is either another sign-in
	// upgrading it, after which the password still matches, or a new
	// password, after which it does not: checking once more tells.
	for range 2 {
		t, err := h.signIn(ctx, cmd, email)
		if !errors.Is(err, errPasswordChanged) {
			return t, err
		}
	}
	return Tokens{}, session.ErrInvalidCredentials
}

// signIn checks the password and, if it is still the user's when the
// session is stored, returns the session's tokens.
func (h *LoginHandler) signIn(ctx context.Context, cmd LoginCommand, email user.Email) (Tokens, error) {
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
	// The slow hashing happens before the transaction, which therefore
	// holds a database connection and the user's lock only briefly.
	var upgraded string
	if rehash {
		if upgraded, err = h.hasher.Hash(ctx, cmd.Password); err != nil {
			return Tokens{}, err
		}
	}
	s, refresh := session.Start(uuid.NewV7(), cmd.AppID, u.ID(), h.clock.Now(), h.policy)
	if u, err = h.store(ctx, s, u.PasswordHash(), upgraded); err != nil {
		return Tokens{}, err
	}
	return tokens(ctx, h.issuer, s, u, refresh)
}

// store adds the session, and the upgraded hash if there is one, provided
// the user may still sign in with the password that matched verified. It
// locks the user, so that a password reset either comes first and is seen
// here, or comes after and ends the session.
func (h *LoginHandler) store(ctx context.Context, s *session.Session, verified, upgraded string) (*user.User, error) {
	var current *user.User
	err := h.transactor.Tx(ctx, func(ctx context.Context) error {
		var err error
		current, err = h.users.Lock(ctx, s.UserID())
		switch {
		case errors.Is(err, user.ErrNotFound):
			return session.ErrInvalidCredentials
		case err != nil:
			return err
		case current.PasswordHash() != verified:
			return errPasswordChanged
		case !current.CanSignIn():
			return session.ErrInvalidCredentials
		}
		if upgraded != "" {
			err = h.users.Update(ctx, s.UserID(), func(u *user.User) error { return u.ChangePassword(upgraded) })
			if err != nil {
				return err
			}
		}
		return h.sessions.Add(ctx, s)
	})
	return current, err
}

func (h *LoginHandler) verifyDecoy(ctx context.Context, password string) error {
	decoy, err := h.decoyHash(ctx)
	if err != nil {
		return err
	}
	_, _, err = h.hasher.Verify(ctx, password, decoy)
	return err
}

// decoyHash returns the decoy, hashing it if no call has managed to yet.
func (h *LoginHandler) decoyHash(ctx context.Context) (string, error) {
	h.decoyMu.Lock()
	defer h.decoyMu.Unlock()
	if h.decoy == "" {
		hash, err := h.hasher.Hash(ctx, "ward decoy password")
		if err != nil {
			return "", err
		}
		h.decoy = hash
	}
	return h.decoy, nil
}
