// Package factor holds the second factors that a sign-in asks for after a
// password or a code: time-based one-time passwords from an authenticator
// app, and the recovery codes that stand in for one.
package factor

import (
	"context"
	"crypto/rand"
	"errors"
	"strings"
	"time"
	"unicode"
	"uuid"

	"github.com/luminyra/seal/otp"
)

// EnrollmentLifetime is how long a new authenticator waits to be confirmed.
const EnrollmentLifetime = 10 * time.Minute

// passwords reads the passwords of authenticator apps: six digits of SHA-1
// every 30 seconds, accepted one period early or late, for clocks that differ
// and hands that are slow. Every enrolled app counts on these parameters.
var passwords = func() *otp.TOTP {
	t, err := otp.NewTOTP(otp.TOTPConfig{Algorithm: otp.SHA1, Digits: 6, Period: 30 * time.Second, Skew: 1})
	if err != nil {
		panic(err)
	}
	return t
}()

var (
	// ErrNotEnrolled reports that the user has no authenticator.
	ErrNotEnrolled = errors.New("factor: no authenticator")
	// ErrInvalidCode reports a password that is wrong or already used.
	ErrInvalidCode = errors.New("factor: invalid code")
	// ErrEnrolled reports that the user has an authenticator already.
	ErrEnrolled = errors.New("factor: authenticator already set")
	// ErrUnavailable reports that ward cannot keep or read authenticator
	// secrets, having no key for them.
	ErrUnavailable = errors.New("factor: authenticators are not available")
)

// TOTP is a user's authenticator, as RFC 6238 describes. Until it is
// confirmed it asks nothing of a sign-in.
type TOTP struct {
	userID      uuid.UUID
	secret      []byte
	confirmedAt *time.Time
	// lastStep is the period of the last password accepted, so that none
	// works twice.
	lastStep  int64
	createdAt time.Time
}

// NewTOTP makes an unconfirmed authenticator with a secret of its own.
func NewTOTP(userID uuid.UUID, now time.Time) *TOTP {
	secret := make([]byte, otp.DefaultSecretSize)
	rand.Read(secret)
	return &TOTP{userID: userID, secret: secret, createdAt: now}
}

// RestoreTOTP rebuilds a stored authenticator. Only repositories call it.
func RestoreTOTP(userID uuid.UUID, secret []byte, confirmedAt *time.Time, lastStep int64, createdAt time.Time) *TOTP {
	return &TOTP{userID: userID, secret: secret, confirmedAt: confirmedAt, lastStep: lastStep, createdAt: createdAt}
}

// Verify accepts the password the authenticator shows now, give or take one
// period, unless it or a later one was accepted before. The first accepted
// confirms the authenticator, within EnrollmentLifetime of its making; later
// it fails with ErrNotEnrolled.
func (t *TOTP) Verify(code string, now time.Time) error {
	if t.confirmedAt == nil && now.Sub(t.createdAt) >= EnrollmentLifetime {
		return ErrNotEnrolled
	}
	step, err := passwords.VerifyAfter(t.secret, code, now, t.lastStep)
	if err != nil {
		return ErrInvalidCode
	}
	t.lastStep = step
	if t.confirmedAt == nil {
		t.confirmedAt = &now
	}
	return nil
}

// Secret returns the shared secret.
func (t *TOTP) Secret() []byte { return t.secret }

// SecretText returns the secret as a person types it into an authenticator.
func (t *TOTP) SecretText() string { return otp.EncodeSecret(t.secret) }

// URI returns the otpauth URI that an authenticator app reads from a QR
// code, listing the account under the issuer. The account must not be empty.
func (t *TOTP) URI(issuer, account string) (string, error) {
	// A colon ends the issuer in the label, and otp takes no control
	// characters, which the name of an app may hold.
	issuer = strings.TrimSpace(strings.Map(func(r rune) rune {
		if r == ':' || unicode.IsControl(r) {
			return -1
		}
		return r
	}, issuer))
	return passwords.URI(t.secret, issuer, account)
}

func (t *TOTP) UserID() uuid.UUID       { return t.userID }
func (t *TOTP) Confirmed() bool         { return t.confirmedAt != nil }
func (t *TOTP) ConfirmedAt() *time.Time { return t.confirmedAt }
func (t *TOTP) LastStep() int64         { return t.lastStep }
func (t *TOTP) CreatedAt() time.Time    { return t.createdAt }

// Method is a kind of second factor.
type Method string

const (
	// AuthenticatorMethod is the six digits an authenticator app shows.
	AuthenticatorMethod Method = "totp"
	// RecoveryMethod is a recovery code.
	RecoveryMethod Method = "recovery_code"
)

// Repository stores authenticators and recovery codes. Removing a user
// removes theirs.
type Repository interface {
	// Enrolled reports whether the user has a confirmed authenticator. It
	// reads no secret.
	Enrolled(ctx context.Context, userID uuid.UUID) (bool, error)
	// TOTP returns the user's authenticator, confirmed or not, or
	// ErrNotEnrolled.
	TOTP(ctx context.Context, userID uuid.UUID) (*TOTP, error)
	// PutTOTP stores t in place of the user's authenticator.
	PutTOTP(ctx context.Context, t *TOTP) error
	// UpdateTOTP applies fn to the user's authenticator and stores it, one
	// call after another. It fails with ErrNotEnrolled, or with fn's error,
	// storing nothing.
	UpdateTOTP(ctx context.Context, userID uuid.UUID, fn func(*TOTP) error) error
	// PutRecoveryCodes stores the digests in place of the user's.
	PutRecoveryCodes(ctx context.Context, userID uuid.UUID, digests []Digest) error
	// UseRecoveryCode removes the user's code of the digest and returns how
	// many are left. It fails with ErrInvalidCode for one they do not have.
	UseRecoveryCode(ctx context.Context, userID uuid.UUID, digest Digest) (left int, err error)
	// RecoveryCodesLeft counts the codes the user has not used.
	RecoveryCodesLeft(ctx context.Context, userID uuid.UUID) (int, error)
	// Remove deletes the user's authenticator and recovery codes. It fails
	// with ErrNotEnrolled when there is no authenticator.
	Remove(ctx context.Context, userID uuid.UUID) error
}
