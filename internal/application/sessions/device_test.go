package sessions_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/devicelogin"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// deviceApps gives every app the fixture knows sign-ins from another device.
type deviceApps struct {
	apps
	off bool
}

func (a *deviceApps) Get(ctx context.Context, id uuid.UUID) (*app.App, error) {
	found, err := a.apps.Get(ctx, id)
	if err == nil {
		found.SetDeviceLogin(!a.off)
	}
	return found, err
}

// approver is a fixture whose user is signed in on a phone, with a second
// factor that they gave there.
type approver struct {
	*fixture
	apps  *deviceApps
	ada   *user.User
	phone *session.Session
}

func setupDevice(t *testing.T) *approver {
	t.Helper()
	f := &approver{fixture: setup(now)}
	f.apps = &deviceApps{policy: &f.policy}
	f.service.Apps = f.apps
	f.ada = f.users.add("ada@example.test", "hashed:correct horse battery", user.Active)
	f.phone = f.signedIn(t, f.ada.ID(), now.Add(-time.Hour))
	return f
}

// signedIn opens a session of the user that began at the time.
func (f *approver) signedIn(t *testing.T, userID uuid.UUID, at time.Time) *session.Session {
	t.Helper()
	s, _ := session.Start(uuid.NewV7(), appID, userID, at, policy)
	if err := f.sessions.Add(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	return s
}

func of(s *session.Session) session.Identity {
	return session.Identity{AppID: s.AppID(), UserID: s.UserID(), SessionID: s.ID()}
}

func (f *approver) begin(t *testing.T, method devicelogin.Method) sessions.BegunDeviceLogin {
	t.Helper()
	ctx := activity.WithClient(t.Context(), activity.Client{IP: "203.0.113.7", UserAgent: "desktop"})
	begun, err := f.service.BeginDeviceLogin(ctx, appID, method, session.Device{ID: "mac-1", Platform: session.MacOS, Name: "Ada's Mac"})
	if err != nil {
		t.Fatal(err)
	}
	return begun
}

// approve claims the sign-in and approves it with the number that its device
// shows.
func (f *approver) approve(t *testing.T, begun sessions.BegunDeviceLogin) string {
	t.Helper()
	if _, err := f.service.ClaimDeviceLogin(t.Context(), of(f.phone), begun.Code); err != nil {
		t.Fatal(err)
	}
	status, err := f.service.DeviceLogin(t.Context(), appID, begun.Secret)
	if err != nil {
		t.Fatal(err)
	}
	completion, err := f.service.ApproveDeviceLogin(t.Context(), of(f.phone), begun.Code, status.Number)
	if err != nil {
		t.Fatal(err)
	}
	return completion
}

func (f *approver) redeem(t *testing.T, id uuid.UUID, secret, completion string) (sessions.Tokens, error) {
	t.Helper()
	return f.service.SignInWithDevice(t.Context(), sessions.DeviceCredentials{AppID: id, Secret: secret, Completion: completion})
}

func (f *approver) refused(t *testing.T, name, secret, completion string) {
	t.Helper()
	before := len(f.sessions.all())
	if _, err := f.redeem(t, appID, secret, completion); !errors.Is(err, devicelogin.ErrInvalid) {
		t.Errorf("%s: %v", name, err)
	}
	if len(f.sessions.all()) != before {
		t.Errorf("%s opened a session", name)
	}
}

func TestSignInByScanning(t *testing.T) {
	f := setupDevice(t)
	begun := f.begin(t, devicelogin.Scan)
	if !begun.ExpiresAt.Equal(now.Add(devicelogin.Lifetime)) {
		t.Fatalf("expires %v", begun.ExpiresAt)
	}
	if s, err := f.service.DeviceLogin(t.Context(), appID, begun.Secret); err != nil || s.State != devicelogin.Waiting || s.Name != "" || s.Number != 0 {
		t.Fatalf("got %+v, %v", s, err)
	}
	f.refused(t, "waiting", begun.Secret, "")

	ctx := activity.WithClient(t.Context(), activity.Client{IP: "203.0.113.7"})
	claimed, err := f.service.ClaimDeviceLogin(ctx, of(f.phone), begun.Code)
	if err != nil || claimed.State != devicelogin.Claimed || claimed.Device != (session.Device{Platform: session.MacOS, Name: "Ada's Mac"}) ||
		!claimed.SameNetwork || len(claimed.Numbers) != 3 || !claimed.CreatedAt.Equal(now) {
		t.Fatalf("got %+v, %v", claimed, err)
	}
	f.refused(t, "claimed", begun.Secret, "")
	status, err := f.service.DeviceLogin(t.Context(), appID, begun.Secret)
	if err != nil || status.State != devicelogin.Claimed || !slices.Contains(claimed.Numbers, status.Number) || status.Name != f.ada.DisplayName() {
		t.Fatalf("got %+v, %v", status, err)
	}
	if completion, err := f.service.ApproveDeviceLogin(t.Context(), of(f.phone), begun.Code, status.Number); err != nil || completion != "" {
		t.Fatalf("got %q, %v", completion, err)
	}

	f.refused(t, "the code for the secret", begun.Code, "")
	f.refused(t, "a wrong secret", begun.Secret+"x", "")
	f.refused(t, "no secret", "", "")
	for _, id := range []uuid.UUID{sharedID, otherID} {
		if _, err := f.redeem(t, id, begun.Secret, ""); !errors.Is(err, devicelogin.ErrInvalid) {
			t.Errorf("another app: %v", err)
		}
	}
	tokens, err := f.redeem(t, appID, begun.Secret, "")
	if err != nil {
		t.Fatal(err)
	}
	made := f.sessions.byToken[seal.HashOpaqueToken(tokens.RefreshToken)]
	if made == nil || made.UserID() != f.ada.ID() || made.AppID() != appID || made.Device().ID != "mac-1" || tokens.SecondFactor != nil {
		t.Fatalf("got %+v", tokens)
	}
	// Nobody proved themselves again.
	if !made.AuthenticatedAt().Equal(f.phone.AuthenticatedAt()) || !made.CreatedAt().Equal(now) {
		t.Errorf("authenticated at %v", made.AuthenticatedAt())
	}
	if got := f.history.kinds(); !slices.Equal(got, []activity.Kind{activity.SignInApproved, activity.SignedIn}) {
		t.Errorf("recorded %v", got)
	}
	f.refused(t, "a replay", begun.Secret, "")
	if again, err := f.service.ClaimDeviceLogin(t.Context(), of(f.phone), begun.Code); err != nil || again.State != devicelogin.SignedIn {
		t.Errorf("the outcome: %+v, %v", again, err)
	}
}

func TestSignInInTheBrowser(t *testing.T) {
	f := setupDevice(t)
	begun := f.begin(t, devicelogin.Browser)
	completion := f.approve(t, begun)
	if completion == "" {
		t.Fatal("no completion")
	}
	f.refused(t, "no completion", begun.Secret, "")
	f.refused(t, "a wrong completion", begun.Secret, begun.Code)
	other := f.begin(t, devicelogin.Browser)
	f.approve(t, other)
	f.refused(t, "the completion of another", other.Secret, completion)
	if _, err := f.redeem(t, appID, begun.Secret, completion); err != nil {
		t.Fatal(err)
	}
}

// An approval is worth no more than the session it came from.
func TestApprovalNeedsAnOpenSession(t *testing.T) {
	t.Run("revoked before", func(t *testing.T) {
		f := setupDevice(t)
		begun := f.begin(t, devicelogin.Browser)
		if _, err := f.service.ClaimDeviceLogin(t.Context(), of(f.phone), begun.Code); err != nil {
			t.Fatal(err)
		}
		f.phone.End(now, session.Revoked)
		if _, err := f.service.ApproveDeviceLogin(t.Context(), of(f.phone), begun.Code, 0); !errors.Is(err, session.ErrInvalidAccessToken) {
			t.Fatalf("got %v", err)
		}
	})
	for name, end := range map[string]func(*testing.T, *approver){
		"revoked between": func(t *testing.T, f *approver) {
			if err := f.service.Revoke(t.Context(), of(f.phone), f.phone.ID()); err != nil {
				t.Fatal(err)
			}
		},
		"signed out everywhere": func(t *testing.T, f *approver) {
			if err := f.service.RevokeAll(t.Context(), of(f.phone)); err != nil {
				t.Fatal(err)
			}
		},
		"disabled":       func(_ *testing.T, f *approver) { f.ada.Disable(user.Disabling{}) },
		"deleted":        func(_ *testing.T, f *approver) { delete(f.users, f.ada.ID()) },
		"session forgot": func(_ *testing.T, f *approver) { clear(f.sessions.byToken) },
	} {
		t.Run(name, func(t *testing.T) {
			f := setupDevice(t)
			begun := f.begin(t, devicelogin.Scan)
			f.approve(t, begun)
			end(t, f)
			f.refused(t, name, begun.Secret, "")
		})
	}
}

func TestDeviceLoginRefusals(t *testing.T) {
	f := setupDevice(t)
	eve := f.signedIn(t, f.users.add("eve@example.test", "hashed:x", user.Active).ID(), now)
	begun := f.begin(t, devicelogin.Scan)
	claimed, err := f.service.ClaimDeviceLogin(t.Context(), of(f.phone), begun.Code)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.ClaimDeviceLogin(t.Context(), of(eve), begun.Code); !errors.Is(err, devicelogin.ErrInvalid) {
		t.Errorf("another user claims: %v", err)
	}
	if _, err := f.service.ClaimDeviceLogin(t.Context(), of(eve), begun.Secret); !errors.Is(err, devicelogin.ErrInvalid) {
		t.Errorf("the secret for the code: %v", err)
	}
	if err := f.service.RefuseDeviceLogin(t.Context(), of(eve), begun.Code); !errors.Is(err, devicelogin.ErrInvalid) {
		t.Errorf("another user refuses: %v", err)
	}
	status, err := f.service.DeviceLogin(t.Context(), appID, begun.Secret)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.service.ApproveDeviceLogin(t.Context(), of(eve), begun.Code, status.Number); !errors.Is(err, devicelogin.ErrInvalid) {
		t.Errorf("another user approves: %v", err)
	}
	wrong := claimed.Numbers[slices.IndexFunc(claimed.Numbers, func(n int) bool { return n != status.Number })]
	if _, err := f.service.ApproveDeviceLogin(t.Context(), of(f.phone), begun.Code, wrong); !errors.Is(err, devicelogin.ErrMismatch) {
		t.Fatalf("another number: %v", err)
	}
	if s, err := f.service.DeviceLogin(t.Context(), appID, begun.Secret); err != nil || s.State != devicelogin.Refused || s.Number != 0 || s.Name != "" {
		t.Errorf("after another number: %+v, %v", s, err)
	}
	if err := f.service.RefuseDeviceLogin(t.Context(), of(f.phone), begun.Code); err != nil {
		t.Errorf("refuse again: %v", err)
	}
	if got := f.history.kinds(); !slices.Equal(got, []activity.Kind{activity.SignInRefused}) {
		t.Errorf("recorded %v", got)
	}

	second := f.begin(t, devicelogin.Scan)
	f.approve(t, second)
	if err := f.service.RefuseDeviceLogin(t.Context(), of(f.phone), second.Code); err != nil {
		t.Fatal(err)
	}
	f.refused(t, "refused after the approval", second.Secret, "")

	third := f.begin(t, devicelogin.Scan)
	f.approve(t, third)
	if err := f.service.CancelDeviceLogin(t.Context(), sharedID, third.Secret); err != nil {
		t.Fatal(err)
	}
	if s, _ := f.service.DeviceLogin(t.Context(), appID, third.Secret); s.State != devicelogin.Approved {
		t.Error("another app cancelled it")
	}
	for _, secret := range []string{third.Secret, third.Secret, "unknown"} {
		if err := f.service.CancelDeviceLogin(t.Context(), appID, secret); err != nil {
			t.Fatal(err)
		}
	}
	f.refused(t, "cancelled", third.Secret, "")
}

func TestDeviceLoginExpires(t *testing.T) {
	f := setupDevice(t)
	waiting, approved := f.begin(t, devicelogin.Scan), f.begin(t, devicelogin.Scan)
	f.approve(t, approved)
	at := func(d time.Duration) { f.service.Clock = clock.Fixed(now.Add(d)) }
	at(devicelogin.RedeemWithin)
	f.refused(t, "long after the approval", approved.Secret, "")
	at(devicelogin.Lifetime)
	if _, err := f.service.ClaimDeviceLogin(t.Context(), of(f.phone), waiting.Code); !errors.Is(err, devicelogin.ErrInvalid) {
		t.Errorf("claim: %v", err)
	}
	if _, err := f.service.DeviceLogin(t.Context(), appID, waiting.Secret); !errors.Is(err, devicelogin.ErrInvalid) {
		t.Errorf("status: %v", err)
	}
}

// The app's login policy holds here as for every sign-in.
func TestDeviceLoginFollowsThePolicy(t *testing.T) {
	f := setupDevice(t)
	f.policy = session.LoginPolicy{MaxSessions: 1}
	begun := f.begin(t, devicelogin.Scan)
	f.approve(t, begun)
	if _, err := f.redeem(t, appID, begun.Secret, ""); err != nil {
		t.Fatal(err)
	}
	if f.phone.EndReason() != session.SessionLimit {
		t.Errorf("the phone's session: %q", f.phone.EndReason())
	}
}

func TestDeviceLoginTurnedOff(t *testing.T) {
	f := setupDevice(t)
	begun := f.begin(t, devicelogin.Scan)
	f.approve(t, begun)
	f.apps.off = true
	who := of(f.phone)
	for name, call := range map[string]func() error{
		"begin": func() error {
			_, err := f.service.BeginDeviceLogin(t.Context(), appID, devicelogin.Scan, session.Device{})
			return err
		},
		"status":  func() error { _, err := f.service.DeviceLogin(t.Context(), appID, begun.Secret); return err },
		"claim":   func() error { _, err := f.service.ClaimDeviceLogin(t.Context(), who, begun.Code); return err },
		"approve": func() error { _, err := f.service.ApproveDeviceLogin(t.Context(), who, begun.Code, 0); return err },
		"sign in": func() error { _, err := f.redeem(t, appID, begun.Secret, ""); return err },
	} {
		if err := call(); !errors.Is(err, app.ErrMethodDisabled) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestDeviceLoginFailures(t *testing.T) {
	f := setupDevice(t)
	f.devices.Refuse = errors.New("too many")
	if _, err := f.service.BeginDeviceLogin(t.Context(), appID, devicelogin.Scan, session.Device{}); !errors.Is(err, f.devices.Refuse) || len(f.devices.Logins) != 0 {
		t.Errorf("over the limit: %v", err)
	}
	f.devices.Refuse = nil
	begun := f.begin(t, devicelogin.Scan)
	f.devices.Broken = errors.New("database down")
	who := of(f.phone)
	for name, call := range map[string]func() error{
		"begin": func() error {
			_, err := f.service.BeginDeviceLogin(t.Context(), appID, devicelogin.Scan, session.Device{})
			return err
		},
		"status":  func() error { _, err := f.service.DeviceLogin(t.Context(), appID, begun.Secret); return err },
		"claim":   func() error { _, err := f.service.ClaimDeviceLogin(t.Context(), who, begun.Code); return err },
		"approve": func() error { _, err := f.service.ApproveDeviceLogin(t.Context(), who, begun.Code, 0); return err },
		"refuse":  func() error { return f.service.RefuseDeviceLogin(t.Context(), who, begun.Code) },
		"cancel":  func() error { return f.service.CancelDeviceLogin(t.Context(), appID, begun.Secret) },
		"sign in": func() error { _, err := f.redeem(t, appID, begun.Secret, ""); return err },
	} {
		if err := call(); !errors.Is(err, f.devices.Broken) {
			t.Errorf("%s: %v", name, err)
		}
	}
}
