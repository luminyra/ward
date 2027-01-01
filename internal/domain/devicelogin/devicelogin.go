// Package devicelogin holds the sign-ins that wait on one device until their
// user approves them on another, or in the browser of the same computer.
package devicelogin

import (
	"cmp"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"errors"
	"math/big"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/period"
	"github.com/luminyra/ward/internal/domain/session"
)

// Method is how the user gets to approve a sign-in.
type Method string

const (
	// Scan: another device reads the code. Its user finds the number again
	// that the waiting device shows once the code was read, so that a code
	// which came to them by message, and not off a screen before them, gets no
	// further without someone on the other end to tell the number.
	Scan Method = "scan"
	// Browser: the browser of the same computer opens the code, and hands the
	// completion of the approval to the app that waits there. A sign-in begun
	// anywhere else never gets it.
	Browser Method = "browser"
)

// State is how a sign-in stands.
type State string

const (
	Waiting State = "waiting"
	// Claimed: a signed-in user read the code and is asked to approve.
	Claimed   State = "claimed"
	Approved  State = "approved"
	SignedIn  State = "signed_in"
	Refused   State = "refused"
	Cancelled State = "cancelled"
)

const (
	// Lifetime is how long a sign-in waits for its approval, unless its app
	// says otherwise, from LeastLifetime to MostLifetime.
	Lifetime      = 3 * time.Minute
	LeastLifetime = time.Minute
	MostLifetime  = 10 * time.Minute
	// RedeemWithin is how long an approved one waits for its device, which
	// asks every few seconds. The outcome shows as long.
	RedeemWithin = time.Minute
	// choices is how many numbers the user chooses from.
	choices = 3
)

var (
	// ErrInvalid reports a sign-in that is unknown, over, or not the caller's.
	ErrInvalid = errors.New("devicelogin: no such sign-in waiting")
	// ErrMismatch reports a number that the waiting device does not show. The
	// sign-in is refused with it.
	ErrMismatch = errors.New("devicelogin: another number")
)

// Digest is the SHA-256 of a code, a secret or a completion, none of which are
// kept.
type Digest = [sha256.Size]byte

// Login is a sign-in that waits.
type Login struct {
	ID     uuid.UUID
	AppID  uuid.UUID
	Method Method
	State  State
	// Code is what the approving device reads, and Secret what the waiting one
	// keeps to itself.
	Code   Digest
	Secret Digest
	// Device and Client are of the waiting device.
	Device session.Device
	Client activity.Client
	// UserID is who claimed it, and SessionID the session that approved it.
	UserID    uuid.UUID
	SessionID uuid.UUID
	// Completion is what a Browser sign-in takes besides the secret.
	Completion Digest
	// Number is what the waiting device shows, one of Numbers.
	Number  int
	Numbers []int

	CreatedAt time.Time
	ExpiresAt time.Time
}

// ValidateLifetime reports a lifetime out of bounds as a validation error. Zero
// stands for the default.
func ValidateLifetime(d time.Duration) error {
	return veto.Field("lifetime", cmp.Or(d, Lifetime), veto.Between(LeastLifetime, MostLifetime), period.WholeMinutes)
}

// Begin returns a sign-in of the device to the app with its code and secret,
// which waits for the lifetime.
func Begin(appID uuid.UUID, method Method, device session.Device, client activity.Client, now time.Time, lifetime time.Duration) (l *Login, code, secret string, err error) {
	if err := veto.All(
		veto.Field("method", method, veto.OneOf(Scan, Browser)),
		veto.Field("device", device, session.Device.Validate),
	); err != nil {
		return nil, "", "", err
	}
	l = &Login{
		ID: uuid.NewV7(), AppID: appID, Method: method, State: Waiting, Device: device, Client: client,
		CreatedAt: now, ExpiresAt: now.Add(lifetime),
	}
	code, l.Code = seal.GenerateOpaqueToken()
	secret, l.Secret = seal.GenerateOpaqueToken()
	if method == Scan {
		for len(l.Numbers) < choices {
			if n := 10 + random(90); !slices.Contains(l.Numbers, n) {
				l.Numbers = append(l.Numbers, n)
			}
		}
		l.Number = l.Numbers[random(choices)]
	}
	return l, code, secret, nil
}

// random returns a number below n. The system's source does not fail but crash.
func random(n int64) int {
	r, _ := rand.Int(rand.Reader, big.NewInt(n))
	return int(r.Int64())
}

// of fails unless the sign-in is the app's and has not expired.
func (l *Login) of(appID uuid.UUID, now time.Time) error {
	if l.AppID != appID || !now.Before(l.ExpiresAt) {
		return ErrInvalid
	}
	return nil
}

// Check fails with ErrInvalid unless the sign-in is the app's and has not
// expired.
func (l *Login) Check(appID uuid.UUID, now time.Time) error { return l.of(appID, now) }

// Claim makes the sign-in the user's, who read its code. Theirs already, it
// stays as it stands.
func (l *Login) Claim(appID, userID uuid.UUID, now time.Time) error {
	if err := l.of(appID, now); err != nil {
		return err
	}
	switch {
	case l.State == Waiting:
		l.State, l.UserID = Claimed, userID
	case l.UserID != userID:
		return ErrInvalid
	}
	return nil
}

// Approve lets the waiting device sign in as the user of the session, who
// claimed it, and returns the completion that a Browser sign-in takes. A number
// that the device does not show refuses the sign-in: Approve then returns
// ErrMismatch, and the change is to be kept.
func (l *Login) Approve(appID, userID, sessionID uuid.UUID, number int, now time.Time) (string, error) {
	if err := l.of(appID, now); err != nil {
		return "", err
	}
	if l.UserID != userID || l.State != Claimed && (l.State != Approved || l.SessionID != sessionID) {
		return "", ErrInvalid
	}
	if l.Method == Scan && number != l.Number {
		l.State = Refused
		return "", ErrMismatch
	}
	l.State, l.SessionID, l.ExpiresAt = Approved, sessionID, now.Add(RedeemWithin)
	if l.Method != Browser {
		return "", nil
	}
	completion, digest := seal.GenerateOpaqueToken()
	l.Completion = digest
	return completion, nil
}

// Refuse turns the sign-in down for the user who claimed it.
func (l *Login) Refuse(appID, userID uuid.UUID, now time.Time) error {
	if err := l.of(appID, now); err != nil {
		return err
	}
	if l.UserID != userID || l.State != Claimed && l.State != Approved && l.State != Refused {
		return ErrInvalid
	}
	l.State = Refused
	return nil
}

// Cancel takes the sign-in back for the device that waits. It reports whether
// there was anything to take back.
func (l *Login) Cancel(appID uuid.UUID, now time.Time) bool {
	if l.of(appID, now) != nil || l.State != Waiting && l.State != Claimed && l.State != Approved {
		return false
	}
	l.State = Cancelled
	return true
}

// Redeemable fails with ErrInvalid unless the sign-in is approved and the
// completion, for a Browser one, is that of its approval.
func (l *Login) Redeemable(appID uuid.UUID, completion string, now time.Time) error {
	if err := l.of(appID, now); err != nil {
		return err
	}
	if l.State != Approved {
		return ErrInvalid
	}
	if l.Method == Browser {
		given := seal.HashOpaqueToken(completion)
		if subtle.ConstantTimeCompare(given[:], l.Completion[:]) != 1 {
			return ErrInvalid
		}
	}
	return nil
}

// Redeem uses the approved sign-in up, once, failing as Redeemable does.
func (l *Login) Redeem(appID uuid.UUID, completion string, now time.Time) error {
	if err := l.Redeemable(appID, completion, now); err != nil {
		return err
	}
	// The approving device sees the outcome for as long as it could have come.
	l.State, l.ExpiresAt = SignedIn, now.Add(RedeemWithin)
	return nil
}

// Repository stores sign-ins. Unknown ones fail with ErrInvalid.
type Repository interface {
	Add(ctx context.Context, l *Login) error
	BySecret(ctx context.Context, secret Digest) (*Login, error)
	// UpdateBySecret and UpdateByCode apply fn and save the sign-in when it
	// succeeds, one update of a sign-in after another. They join a transaction
	// of ctx.
	UpdateBySecret(ctx context.Context, secret Digest, fn func(*Login) error) error
	UpdateByCode(ctx context.Context, code Digest, fn func(*Login) error) error
}
