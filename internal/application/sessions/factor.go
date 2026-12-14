package sessions

import (
	"context"
	"errors"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/factor"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// SecondFactor is a sign-in that waits for its second factor.
type SecondFactor struct {
	// ChallengeID names it to VerifyFactor.
	ChallengeID uuid.UUID
	Methods     []factor.Method
	ExpiresAt   time.Time
}

// FactorCredentials finish a sign-in that waits for its second factor.
type FactorCredentials struct {
	AppID       uuid.UUID
	ChallengeID string
	// Code is the authenticator's six digits or a recovery code.
	Code string
}

// FactorGuesses limits the entries of second factors.
type FactorGuesses interface {
	// Allow counts an entry for the user's account while it has the password,
	// so that a new password starts a new budget, and whoever knew the old one
	// cannot keep the owner out.
	Allow(ctx context.Context, userID uuid.UUID, password factor.Digest) error
}

// VerifyFactor finishes a sign-in with the user's second factor. It fails
// with factor.ErrNoPending when the sign-in is not waiting, having expired,
// been finished or tried too often, or the password having changed since;
// with factor.ErrInvalidCode; and as Login does when the policy refuses, which
// leaves the code unspent.
func (s *Service) VerifyFactor(ctx context.Context, c FactorCredentials) (Tokens, error) {
	if err := veto.All(
		veto.Field("challenge_id", c.ChallengeID, veto.Required),
		veto.Field("code", c.Code, veto.Required),
	); err != nil {
		return Tokens{}, err
	}
	a, err := s.Apps.Get(ctx, c.AppID)
	if err != nil {
		return Tokens{}, err
	}
	id, err := uuid.Parse(c.ChallengeID)
	if err != nil {
		return Tokens{}, factor.ErrNoPending
	}
	found, err := s.Pending.Find(ctx, a.ID(), id)
	if err != nil {
		return Tokens{}, err
	}
	u, err := s.Users.Get(ctx, found.UserID())
	if errors.Is(err, user.ErrNotFound) {
		return Tokens{}, factor.ErrNoPending
	}
	if err != nil {
		return Tokens{}, err
	}
	// A sign-in that is over takes no code, and none of the account's budget.
	if !u.CanSignIn() || found.Check(s.Clock.Now(), u.PasswordHash()) != nil {
		return Tokens{}, factor.ErrNoPending
	}
	// Right or wrong, the entry counts against the account, or signing in
	// again and again would give a guesser tries without end.
	if err := s.Guesses.Allow(ctx, u.ID(), found.Password()); err != nil {
		return Tokens{}, err
	}
	// Authenticators show their digits in groups.
	code := strings.ReplaceAll(c.Code, " ", "")
	// The code is spent in the transaction that starts the session, so that a
	// sign-in refused after it costs nothing. A wrong one commits without a
	// session, to keep the try counted.
	var wrong error
	t, err := s.open(ctx, a, uuid.NewV7(), u.ID(), found.Device(), bothFactors, func(ctx context.Context, current *user.User) (*user.User, error) {
		wrong = nil
		err := s.spend(ctx, a, id, current, code)
		if errors.Is(err, factor.ErrInvalidCode) {
			wrong = err
			return nil, s.record(ctx, current.ID(), activity.FactorRejected)
		}
		return current, err
	})
	switch {
	case wrong != nil && err == nil:
		return Tokens{}, wrong
	case errors.Is(err, session.ErrInvalidCredentials), errors.Is(err, factor.ErrNotEnrolled):
		// The account or its authenticator went while the sign-in waited.
		return Tokens{}, factor.ErrNoPending
	}
	return t, err
}

// spend uses the waiting sign-in up on the code of its user.
func (s *Service) spend(ctx context.Context, a *app.App, id uuid.UUID, u *user.User, code string) error {
	recovery := factor.IsRecoveryCode(code)
	_, err := s.Pending.Use(ctx, a.ID(), id, func(ctx context.Context, p *factor.Pending) error {
		if err := p.Try(s.Clock.Now(), u.PasswordHash()); err != nil {
			return err
		}
		if recovery {
			_, err := s.Factors.UseRecoveryCode(ctx, u.ID(), factor.RecoveryDigest(code))
			return err
		}
		return s.Factors.UpdateTOTP(ctx, u.ID(), func(t *factor.TOTP) error {
			if !t.Confirmed() {
				return factor.ErrNotEnrolled
			}
			return t.Verify(code, s.Clock.Now())
		})
	})
	if err != nil || !recovery {
		return err
	}
	return s.record(ctx, u.ID(), activity.RecoveryCodeUsed)
}

// hold keeps the sign-in of a user with a second factor until they give it,
// and returns nil for a user without one.
func (s *Service) hold(ctx context.Context, a *app.App, u *user.User, device session.Device) (*factor.Pending, error) {
	enrolled, err := s.Factors.Enrolled(ctx, u.ID())
	if err != nil || !enrolled {
		return nil, err
	}
	p := factor.NewPending(uuid.NewV7(), a.ID(), u.ID(), u.PasswordHash(), device, s.Clock.Now())
	return p, s.Pending.Add(ctx, p)
}
