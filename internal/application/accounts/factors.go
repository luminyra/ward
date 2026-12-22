package accounts

import (
	"cmp"
	"context"
	"strings"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/factor"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// FactorStatus is what second factor an account has.
type FactorStatus struct {
	TOTP bool
	// RecoveryCodes counts those not used.
	RecoveryCodes int
}

// Enrollment is an authenticator awaiting the first code it shows.
type Enrollment struct {
	// Secret is what to type into an authenticator app, and URI what to show
	// it as a QR code.
	Secret string
	URI    string
}

// FactorStatus reports the second factor of the account.
func (s *Service) FactorStatus(ctx context.Context, who session.Identity) (FactorStatus, error) {
	on, err := s.Factors.Enrolled(ctx, who.UserID)
	if err != nil || !on {
		return FactorStatus{}, err
	}
	left, err := s.Factors.RecoveryCodesLeft(ctx, who.UserID)
	return FactorStatus{TOTP: true, RecoveryCodes: left}, err
}

// EnrollTOTP makes a secret for the user's authenticator, which asks nothing
// of a sign-in until ConfirmTOTP takes a code from it; enrolling again
// replaces an unconfirmed one. The caller confirms it as for SetUsername. It
// fails with factor.ErrEnrolled for an account with an authenticator, with
// user.ErrEmailUnverified or user.ErrPhoneUnverified for one that may not be
// its owner's yet, and with factor.ErrUnavailable when ward cannot keep
// secrets.
func (s *Service) EnrollTOTP(ctx context.Context, who session.Identity, password string) (Enrollment, error) {
	u, err := s.sensitive(ctx, who, password)
	if err != nil {
		return Enrollment{}, err
	}
	if err := proven(u); err != nil {
		return Enrollment{}, err
	}
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return Enrollment{}, err
	}
	t := factor.NewTOTP(u.ID(), s.Clock.Now())
	// A user who signs in at an identity provider alone has no handle.
	uri, err := t.URI(a.Name(), cmp.Or(u.Handle().String(), u.ID().String()))
	if err != nil {
		return Enrollment{}, err
	}
	err = s.confirmed(ctx, who, u, func(ctx context.Context, current *user.User) error {
		on, err := s.Factors.Enrolled(ctx, current.ID())
		if err != nil {
			return err
		}
		if on {
			return factor.ErrEnrolled
		}
		return s.Factors.PutTOTP(ctx, t)
	})
	if err != nil {
		return Enrollment{}, err
	}
	return Enrollment{Secret: t.SecretText(), URI: uri}, nil
}

// ConfirmTOTP turns the second factor on, once code shows that the user's
// authenticator has the secret, and returns the recovery codes, which are
// shown this once. The user's other sessions end, as none was asked for the
// factor. It fails with factor.ErrNotEnrolled without EnrollTOTP or once
// factor.EnrollmentLifetime has passed since, factor.ErrEnrolled once
// confirmed and factor.ErrInvalidCode. An entry counts as a guess at the
// account.
func (s *Service) ConfirmTOTP(ctx context.Context, who session.Identity, code string) ([]string, error) {
	if err := veto.Field("code", code, veto.Required); err != nil {
		return nil, err
	}
	u, err := s.Users.Get(ctx, who.UserID)
	if err != nil {
		return nil, err
	}
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return nil, err
	}
	if err := s.Guesses.Allow(ctx, u.PoolID(), u.Handle()); err != nil {
		return nil, err
	}
	codes, digests := factor.NewRecoveryCodes()
	err = s.confirmed(ctx, who, u, func(ctx context.Context, current *user.User) error {
		if err := proven(current); err != nil {
			return err
		}
		err := s.Factors.UpdateTOTP(ctx, current.ID(), func(t *factor.TOTP) error {
			if t.Confirmed() {
				return factor.ErrEnrolled
			}
			return t.Verify(digitsOf(code), s.Clock.Now())
		})
		if err != nil {
			return err
		}
		if err := s.Factors.PutRecoveryCodes(ctx, current.ID(), digests); err != nil {
			return err
		}
		if err := s.revoke(ctx, current.ID(), who.SessionID, session.TwoFactorEnabled); err != nil {
			return err
		}
		if err := s.record(ctx, current.ID(), activity.TOTPEnabled); err != nil {
			return err
		}
		return s.notify(ctx, a, TwoFactorEnabledMail, current.Email())
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// DisableTOTP turns the second factor off, removing the authenticator and
// the recovery codes. The caller confirms it as for SetUsername. It fails
// with factor.ErrNotEnrolled when it is off.
func (s *Service) DisableTOTP(ctx context.Context, who session.Identity, password string) error {
	u, err := s.sensitive(ctx, who, password)
	if err != nil {
		return err
	}
	a, err := s.Apps.Get(ctx, who.AppID)
	if err != nil {
		return err
	}
	return s.confirmed(ctx, who, u, func(ctx context.Context, current *user.User) error {
		on, err := s.Factors.Enrolled(ctx, current.ID())
		if err != nil {
			return err
		}
		if !on {
			return factor.ErrNotEnrolled
		}
		if err := s.Factors.Remove(ctx, current.ID()); err != nil {
			return err
		}
		if err := s.record(ctx, current.ID(), activity.TOTPDisabled); err != nil {
			return err
		}
		return s.notify(ctx, a, TwoFactorDisabledMail, current.Email())
	})
}

// RegenerateRecoveryCodes replaces the recovery codes and returns the new
// ones, shown this once. The caller confirms it as for SetUsername. It fails
// with factor.ErrNotEnrolled when the second factor is off.
func (s *Service) RegenerateRecoveryCodes(ctx context.Context, who session.Identity, password string) ([]string, error) {
	u, err := s.sensitive(ctx, who, password)
	if err != nil {
		return nil, err
	}
	codes, digests := factor.NewRecoveryCodes()
	err = s.confirmed(ctx, who, u, func(ctx context.Context, current *user.User) error {
		on, err := s.Factors.Enrolled(ctx, current.ID())
		if err != nil {
			return err
		}
		if !on {
			return factor.ErrNotEnrolled
		}
		if err := s.Factors.PutRecoveryCodes(ctx, current.ID(), digests); err != nil {
			return err
		}
		return s.record(ctx, current.ID(), activity.RecoveryCodesRegenerated)
	})
	if err != nil {
		return nil, err
	}
	return codes, nil
}

// sensitive checks that the account's owner asks, by their password or, for
// an account without one, their recent sign-in, and returns the user. Change
// the account under confirmed afterwards.
func (s *Service) sensitive(ctx context.Context, who session.Identity, password string) (*user.User, error) {
	u, err := s.Users.Get(ctx, who.UserID)
	if err != nil {
		return nil, err
	}
	if err := passwordGiven(u, "password", password); err != nil {
		return nil, err
	}
	return u, s.confirm(ctx, who, u, password)
}

// proven refuses a further way in to an account whose maker has proven
// nothing that makes it theirs: it would outlast the owner of the address or
// number taking the account.
func proven(u *user.User) error {
	switch {
	case u.EmailUnproven():
		return user.ErrEmailUnverified
	case u.Claimable():
		return user.ErrPhoneUnverified
	}
	return nil
}

// digitsOf drops the spaces that authenticators group their digits with.
func digitsOf(code string) string { return strings.ReplaceAll(code, " ", "") }
