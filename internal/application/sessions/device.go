package sessions

import (
	"context"
	"errors"
	"net/netip"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/devicelogin"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// DeviceThrottle limits how many sign-ins one client begins that wait for
// another device.
type DeviceThrottle interface {
	AllowBegin(ctx context.Context) error
}

// BegunDeviceLogin is a sign-in that waits for its approval, as the device that
// began it is told.
type BegunDeviceLogin struct {
	Code      string
	Secret    string
	ExpiresAt time.Time
}

// DeviceLoginStatus is how a sign-in stands, for the device that waits.
type DeviceLoginStatus struct {
	State devicelogin.State
	// Name is of the user who claimed it, empty for one without any.
	Name string
	// Number is zero until it is to be shown.
	Number    int
	ExpiresAt time.Time
}

// ClaimedDeviceLogin is a sign-in as its claimant is told of it.
type ClaimedDeviceLogin struct {
	State  devicelogin.State
	Method devicelogin.Method
	Device session.Device
	// SameNetwork says that the device asked from the claimant's address.
	SameNetwork bool
	Numbers     []int
	CreatedAt   time.Time
	ExpiresAt   time.Time
}

// DeviceCredentials collect the session of an approved sign-in.
type DeviceCredentials struct {
	AppID  uuid.UUID
	Secret string
	// Completion is what the approval gave, for devicelogin.Browser.
	Completion string
}

// deviceApp returns the app if users may approve sign-ins to it on another
// device, and otherwise fails with app.ErrMethodDisabled.
func (s *Service) deviceApp(ctx context.Context, appID uuid.UUID) (*app.App, error) {
	a, err := s.Apps.Get(ctx, appID)
	if err == nil && !a.DeviceLogin() {
		err = app.ErrMethodDisabled
	}
	return a, err
}

// BeginDeviceLogin starts a sign-in of the device that waits for its approval.
func (s *Service) BeginDeviceLogin(ctx context.Context, appID uuid.UUID, method devicelogin.Method, device session.Device) (BegunDeviceLogin, error) {
	a, err := s.deviceApp(ctx, appID)
	if err != nil {
		return BegunDeviceLogin{}, err
	}
	l, code, secret, err := devicelogin.Begin(a.ID(), method, device, activity.ClientFrom(ctx), s.Clock.Now(), a.DeviceLoginLifetime())
	if err != nil {
		return BegunDeviceLogin{}, err
	}
	if err := s.DeviceThrottle.AllowBegin(ctx); err != nil {
		return BegunDeviceLogin{}, err
	}
	if err := s.DeviceLogins.Add(ctx, l); err != nil {
		return BegunDeviceLogin{}, err
	}
	return BegunDeviceLogin{Code: code, Secret: secret, ExpiresAt: l.ExpiresAt}, nil
}

// DeviceLogin tells the waiting device how its sign-in stands. It fails with
// devicelogin.ErrInvalid.
func (s *Service) DeviceLogin(ctx context.Context, appID uuid.UUID, secret string) (DeviceLoginStatus, error) {
	a, err := s.deviceApp(ctx, appID)
	if err != nil {
		return DeviceLoginStatus{}, err
	}
	l, err := s.DeviceLogins.BySecret(ctx, seal.HashOpaqueToken(secret))
	if err == nil {
		err = l.Check(a.ID(), s.Clock.Now())
	}
	if err != nil {
		return DeviceLoginStatus{}, err
	}
	status := DeviceLoginStatus{State: l.State, ExpiresAt: l.ExpiresAt}
	if l.State != devicelogin.Claimed && l.State != devicelogin.Approved {
		return status, nil
	}
	status.Number = l.Number
	u, err := s.Users.Get(ctx, l.UserID)
	if errors.Is(err, user.ErrNotFound) {
		return DeviceLoginStatus{}, devicelogin.ErrInvalid
	}
	if err != nil {
		return DeviceLoginStatus{}, err
	}
	// Never the address or the number, which whoever shows a code to be read
	// could collect.
	if status.Name = u.DisplayName(); status.Name == "" {
		status.Name = u.Username()
	}
	return status, nil
}

// CancelDeviceLogin takes the sign-in back for the device that waits, if there
// is anything to take back.
func (s *Service) CancelDeviceLogin(ctx context.Context, appID uuid.UUID, secret string) error {
	err := s.DeviceLogins.UpdateBySecret(ctx, seal.HashOpaqueToken(secret), func(l *devicelogin.Login) error {
		l.Cancel(appID, s.Clock.Now())
		return nil
	})
	if errors.Is(err, devicelogin.ErrInvalid) {
		return nil
	}
	return err
}

// ClaimDeviceLogin makes the sign-in of the code the user's to approve or
// refuse, and tells them of it. It fails with devicelogin.ErrInvalid.
func (s *Service) ClaimDeviceLogin(ctx context.Context, who session.Identity, code string) (ClaimedDeviceLogin, error) {
	a, err := s.deviceApp(ctx, who.AppID)
	if err != nil {
		return ClaimedDeviceLogin{}, err
	}
	var claimed ClaimedDeviceLogin
	err = s.DeviceLogins.UpdateByCode(ctx, seal.HashOpaqueToken(code), func(l *devicelogin.Login) error {
		if err := l.Claim(a.ID(), who.UserID, s.Clock.Now()); err != nil {
			return err
		}
		device := l.Device
		device.ID = ""
		claimed = ClaimedDeviceLogin{
			State: l.State, Method: l.Method, Device: device, SameNetwork: sameNetwork(l.Client.IP, activity.ClientFrom(ctx).IP),
			Numbers: l.Numbers, CreatedAt: l.CreatedAt, ExpiresAt: l.ExpiresAt,
		}
		return nil
	})
	return claimed, err
}

// sameNetwork reports whether two addresses are likely behind one connection:
// the same IPv4 address, or IPv6 ones of a /64.
func sameNetwork(a, b string) bool {
	x, errX := netip.ParseAddr(a)
	y, errY := netip.ParseAddr(b)
	if errX != nil || errY != nil {
		return false
	}
	if x == y {
		return true
	}
	prefix, err := x.Prefix(64)
	return err == nil && x.Is6() && y.Is6() && prefix.Contains(y)
}

// ApproveDeviceLogin lets the device of the code sign in as the user, who
// claimed it and found the number that the device shows. It returns the
// completion for a devicelogin.Browser sign-in. It fails with
// devicelogin.ErrInvalid; with devicelogin.ErrMismatch, which refuses the
// sign-in; and with session.ErrInvalidAccessToken when the approving session
// has ended meanwhile.
func (s *Service) ApproveDeviceLogin(ctx context.Context, who session.Identity, code string, number int) (string, error) {
	a, err := s.deviceApp(ctx, who.AppID)
	if err != nil {
		return "", err
	}
	var (
		completion string
		mismatch   error
	)
	err = s.Tx.Tx(ctx, func(ctx context.Context) error {
		mismatch = nil
		// The user's lock, taken before the sign-in's as open does, under which
		// sessions are revoked.
		u, err := s.Users.Lock(ctx, who.UserID)
		if errors.Is(err, user.ErrNotFound) || err == nil && !u.CanSignIn() {
			return session.ErrInvalidAccessToken
		}
		if err != nil {
			return err
		}
		if _, err := s.approving(ctx, who.UserID, who.SessionID); err != nil {
			if errors.Is(err, devicelogin.ErrInvalid) {
				return session.ErrInvalidAccessToken
			}
			return err
		}
		if err := s.DeviceLogins.UpdateByCode(ctx, seal.HashOpaqueToken(code), func(l *devicelogin.Login) error {
			var err error
			completion, err = l.Approve(a.ID(), who.UserID, who.SessionID, number, s.Clock.Now())
			if errors.Is(err, devicelogin.ErrMismatch) {
				mismatch = err // Kept, as the refusal is.
				return nil
			}
			return err
		}); err != nil {
			return err
		}
		kind := activity.SignInApproved
		if mismatch != nil {
			kind = activity.SignInRefused
		}
		return s.record(ctx, who.UserID, kind)
	})
	if err == nil {
		err = mismatch
	}
	if err != nil {
		return "", err
	}
	return completion, nil
}

// RefuseDeviceLogin turns down the sign-in of the code, which the user claimed.
// It fails with devicelogin.ErrInvalid.
func (s *Service) RefuseDeviceLogin(ctx context.Context, who session.Identity, code string) error {
	return s.Tx.Tx(ctx, func(ctx context.Context) error {
		again := false
		if err := s.DeviceLogins.UpdateByCode(ctx, seal.HashOpaqueToken(code), func(l *devicelogin.Login) error {
			again = l.State == devicelogin.Refused
			return l.Refuse(who.AppID, who.UserID, s.Clock.Now())
		}); err != nil || again {
			return err
		}
		return s.record(ctx, who.UserID, activity.SignInRefused)
	})
}

// approving returns the user's session that approves a sign-in, which must be
// open, or fails with devicelogin.ErrInvalid.
func (s *Service) approving(ctx context.Context, userID, sessionID uuid.UUID) (*session.Session, error) {
	found, err := s.Sessions.Get(ctx, sessionID)
	if errors.Is(err, session.ErrNotFound) || err == nil && (found.UserID() != userID || !found.Open(s.Clock.Now())) {
		return nil, devicelogin.ErrInvalid
	}
	return found, err
}

// SignInWithDevice starts the session of an approved sign-in on the device that
// waited for it, once. It fails with devicelogin.ErrInvalid, also when the
// approving session has ended or the account may not be used, and as Login does
// when the policy refuses.
//
// The approving session passed whatever factors the account asks for: turning
// a second one on ends the sessions that were not asked. So none is asked for
// here. The new session counts as authenticated when the approving one was:
// nobody proved themselves anew, and an access token that leaked must not turn
// into a sign-in recent enough to change the account.
func (s *Service) SignInWithDevice(ctx context.Context, c DeviceCredentials) (Tokens, error) {
	a, err := s.deviceApp(ctx, c.AppID)
	if err != nil {
		return Tokens{}, err
	}
	digest := seal.HashOpaqueToken(c.Secret)
	l, err := s.DeviceLogins.BySecret(ctx, digest)
	if err == nil {
		err = l.Redeemable(a.ID(), c.Completion, s.Clock.Now())
	}
	if err != nil {
		return Tokens{}, err
	}
	var authenticated time.Time
	t, err := s.open(ctx, a, uuid.NewV7(), l.UserID, l.Device, bothFactors, func(ctx context.Context, u *user.User) (*user.User, error) {
		// Under the user's lock, under which sessions are revoked.
		by, err := s.approving(ctx, u.ID(), l.SessionID)
		if err != nil {
			return nil, err
		}
		authenticated = by.AuthenticatedAt()
		err = s.DeviceLogins.UpdateBySecret(ctx, digest, func(found *devicelogin.Login) error {
			if found.UserID != u.ID() || found.SessionID != by.ID() {
				return devicelogin.ErrInvalid
			}
			return found.Redeem(a.ID(), c.Completion, s.Clock.Now())
		})
		return u, err
	}, func(_ context.Context, started *session.Session, _ *user.User) error {
		started.AuthenticatedOn(authenticated)
		return nil
	})
	if errors.Is(err, session.ErrInvalidCredentials) {
		return Tokens{}, devicelogin.ErrInvalid
	}
	return t, err
}
