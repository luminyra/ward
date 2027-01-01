package sessions_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/passkey"
	"github.com/luminyra/ward/internal/domain/passkey/passkeytest"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// passkeyApps gives every app the fixture knows passkeys of example.com.
type passkeyApps struct{ apps }

func (a passkeyApps) Get(ctx context.Context, id uuid.UUID) (*app.App, error) {
	found, err := a.apps.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	return found, found.SetPasskeys("example.com", nil)
}

// passkeyed is a fixture whose user has a passkey on a device, as well as a
// second factor, which a passkey does not ask for.
type passkeyed struct {
	*enrolled
	device  *passkeytest.Authenticator
	passkey *passkey.Passkey
}

func setupPasskey(t *testing.T) *passkeyed {
	t.Helper()
	f := &passkeyed{enrolled: setupFactor(), device: passkeytest.New("https://example.com")}
	f.service.Apps = passkeyApps{apps{policy: &f.policy}}
	f.passkey = f.register(t, f.ada.ID(), f.device)
	return f
}

// register gives the user a passkey on the device.
func (f *passkeyed) register(t *testing.T, userID uuid.UUID, device *passkeytest.Authenticator) *passkey.Passkey {
	t.Helper()
	c := passkey.NewRegistrationChallenge(appID, userID, uuid.NewV7(), now)
	options := c.CreationOptions("example.com", "Shop", "ada", "Ada", nil, now)
	p, err := c.Register(device.Register(options), "example.com", []string{"https://example.com"}, "phone", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.passkeys.Add(t.Context(), p); err != nil {
		t.Fatal(err)
	}
	return p
}

// answer asks for a passkey and returns the device's answer.
func (f *passkeyed) answer(t *testing.T) sessions.PasskeyCredentials {
	t.Helper()
	r, err := f.service.BeginPasskey(t.Context(), appID)
	if err != nil {
		t.Fatal(err)
	}
	return sessions.PasskeyCredentials{AppID: appID, ChallengeID: r.ChallengeID.String(), Credential: f.device.Assert(r.Options)}
}

func TestSignInWithPasskey(t *testing.T) {
	f := setupPasskey(t)
	f.device.Count = 7
	c := f.answer(t)
	c.Device = session.Device{Platform: session.IOS}
	tokens, err := f.service.SignInWithPasskey(t.Context(), c)
	if err != nil {
		t.Fatal(err)
	}
	// No second factor is asked for, though the account has one.
	if tokens.SecondFactor != nil || tokens.RefreshToken == "" || len(f.sessions.all()) != 1 ||
		f.sessions.all()[0].UserID() != f.ada.ID() || f.sessions.all()[0].Device().Platform != session.IOS {
		t.Fatalf("got %+v", tokens)
	}
	stored := f.passkeys.Keys[f.passkey.ID()]
	if stored.SignCount() != 7 || stored.LastUsedAt() == nil || !stored.LastUsedAt().Equal(now) {
		t.Fatalf("kept %d, %v", stored.SignCount(), stored.LastUsedAt())
	}
	if got := f.history.kinds(); !slices.Equal(got, []activity.Kind{activity.SignedIn}) {
		t.Errorf("recorded %v", got)
	}

	// An answer works once.
	if _, err := f.service.SignInWithPasskey(t.Context(), c); !errors.Is(err, passkey.ErrNoChallenge) {
		t.Errorf("again: %v", err)
	}
	// A count that does not move on is a copy of the authenticator.
	if _, err := f.service.SignInWithPasskey(t.Context(), f.answer(t)); !errors.Is(err, passkey.ErrInvalid) {
		t.Errorf("an old count: %v", err)
	}
	if len(f.sessions.all()) != 1 {
		t.Fatal("a refused sign-in opened a session")
	}
}

// Apps of one domain take each other's passkeys only when they share users.
func TestSignInWithPasskeyAcrossApps(t *testing.T) {
	f := setupPasskey(t)
	sign := func(id uuid.UUID) error {
		r, err := f.service.BeginPasskey(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		_, err = f.service.SignInWithPasskey(t.Context(), sessions.PasskeyCredentials{
			AppID: id, ChallengeID: r.ChallengeID.String(), Credential: f.device.Assert(r.Options),
		})
		return err
	}
	if err := sign(otherID); !errors.Is(err, passkey.ErrInvalid) || len(f.sessions.all()) != 0 {
		t.Fatalf("an account of another pool signed in: %v", err)
	}
	if err := sign(sharedID); err != nil {
		t.Fatal(err)
	}
}

func TestSignInWithPasskeyRefusals(t *testing.T) {
	f := setupPasskey(t)
	refused := func(name string, c sessions.PasskeyCredentials, want error) {
		t.Helper()
		if _, err := f.service.SignInWithPasskey(t.Context(), c); !errors.Is(err, want) {
			t.Errorf("%s: got %v, want %v", name, err, want)
		}
	}
	_, err := f.service.SignInWithPasskey(t.Context(), sessions.PasskeyCredentials{AppID: appID})
	if invalid, ok := errors.AsType[*veto.Error](err); !ok || len(invalid.Violations) != 2 {
		t.Errorf("nothing given: %v", err)
	}
	c := f.answer(t)
	c.ChallengeID = "nope"
	refused("a malformed challenge", c, passkey.ErrNoChallenge)
	c.ChallengeID = uuid.NewV7().String()
	refused("an unknown challenge", c, passkey.ErrNoChallenge)
	c = f.answer(t)
	c.AppID = otherID
	refused("another app's challenge", c, passkey.ErrNoChallenge)
	c = f.answer(t)
	c.Credential = []byte("{}")
	refused("garbage", c, passkey.ErrInvalid)
	// A registration's challenge signs no one in.
	registration := passkey.NewRegistrationChallenge(appID, f.ada.ID(), uuid.NewV7(), now)
	if err := f.passkeys.Challenges().Add(t.Context(), registration); err != nil {
		t.Fatal(err)
	}
	refused("a registration's challenge", sessions.PasskeyCredentials{
		AppID: appID, ChallengeID: registration.ID().String(), Credential: f.device.Assert(registration.RequestOptions("example.com", now)),
	}, passkey.ErrNoChallenge)

	stranger := passkeytest.New("https://example.com")
	stranger.UserHandle = f.device.UserHandle
	known := f.device
	f.device = stranger
	refused("an unknown passkey", f.answer(t), passkey.ErrInvalid)
	f.device = known

	f.device.Origin = "https://evil.test"
	refused("another origin", f.answer(t), passkey.ErrInvalid)
	f.device.Origin = "https://example.com"

	late := f.answer(t)
	f.service.Clock = clock.Fixed(now.Add(passkey.ChallengeLifetime))
	refused("a late answer", late, passkey.ErrNoChallenge)
	f.service.Clock = clock.Fixed(now)

	f.users[f.ada.ID()] = user.Restore(f.ada.ID(), appID, f.ada.Claims(), "", "hashed:pw", user.Disabled, now)
	refused("a disabled account", f.answer(t), session.ErrInvalidCredentials)
	f.device.Origin = "https://evil.test"
	refused("another origin, disabled", f.answer(t), passkey.ErrInvalid)
	f.device.Origin = "https://example.com"
	// The passkey of a user that is gone.
	delete(f.users, f.ada.ID())
	refused("no account", f.answer(t), passkey.ErrInvalid)
	if len(f.sessions.all()) != 0 {
		t.Fatal("a refused sign-in opened a session")
	}
}

func TestPasskeysAreOffUntilSet(t *testing.T) {
	f := setup(now)
	if _, err := f.service.BeginPasskey(t.Context(), appID); !errors.Is(err, app.ErrMethodDisabled) {
		t.Errorf("begin: %v", err)
	}
	c := sessions.PasskeyCredentials{AppID: appID, ChallengeID: uuid.NewV7().String(), Credential: []byte("{}")}
	if _, err := f.service.SignInWithPasskey(t.Context(), c); !errors.Is(err, app.ErrMethodDisabled) {
		t.Errorf("sign in: %v", err)
	}
	c.AppID = uuid.NewV7()
	if _, err := f.service.SignInWithPasskey(t.Context(), c); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("an unknown app: %v", err)
	}
	if _, err := f.service.BeginPasskey(t.Context(), c.AppID); !errors.Is(err, app.ErrNotFound) {
		t.Errorf("an unknown app: %v", err)
	}
}

func TestPasskeyFailures(t *testing.T) {
	f := setupPasskey(t)
	c := f.answer(t)
	down := errors.New("database down")
	f.passkeys.Err = down
	if _, err := f.service.SignInWithPasskey(t.Context(), c); !errors.Is(err, down) {
		t.Errorf("sign in: %v", err)
	}
	if _, err := f.service.BeginPasskey(t.Context(), appID); !errors.Is(err, down) {
		t.Errorf("begin: %v", err)
	}
	// Once the challenge is taken, a failure to look up the passkey is one.
	f.passkeys.Err = nil
	c = f.answer(t)
	f.service.Passkeys = brokenFind{f.passkeys, down}
	if _, err := f.service.SignInWithPasskey(t.Context(), c); !errors.Is(err, down) {
		t.Errorf("find: %v", err)
	}
	// As is one under the user's lock.
	f.service.Passkeys = f.passkeys
	c = f.answer(t)
	f.service.Passkeys = &brokenSecondFind{Memory: f.passkeys, err: down}
	if _, err := f.service.SignInWithPasskey(t.Context(), c); !errors.Is(err, down) {
		t.Errorf("find again: %v", err)
	}
}

type brokenFind struct {
	*passkeytest.Memory
	err error
}

func (b brokenFind) Find(context.Context, string, []byte) (*passkey.Passkey, error) {
	return nil, b.err
}

type brokenSecondFind struct {
	*passkeytest.Memory
	err   error
	calls int
}

func (b *brokenSecondFind) Find(ctx context.Context, rpID string, id []byte) (*passkey.Passkey, error) {
	if b.calls++; b.calls > 1 {
		return nil, b.err
	}
	return b.Memory.Find(ctx, rpID, id)
}

// Whoever proves an address takes the account, so passkeys that another made
// meanwhile go with their password.
func TestCodeSignInRemovesAnUnprovenAccountsPasskeys(t *testing.T) {
	f := setupCodes()
	squatted := f.users.add("ada@example.test", "hashed:pw", user.Active)
	other := &passkeyed{enrolled: &enrolled{fixture: f.fixture}}
	other.register(t, squatted.ID(), passkeytest.New("https://example.com"))
	if _, err := f.service.SignInWithCode(t.Context(), f.send(t, "ada@example.test")); err != nil {
		t.Fatal(err)
	}
	if len(f.passkeys.Keys) != 0 || !slices.Contains(f.history.kinds(), activity.PasskeyRemoved) {
		t.Fatalf("kept %d passkeys", len(f.passkeys.Keys))
	}
}
