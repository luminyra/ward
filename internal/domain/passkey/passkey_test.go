package passkey_test

import (
	"encoding/json"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/passkey"
	"github.com/luminyra/ward/internal/domain/passkey/passkeytest"
)

const (
	rpID   = "example.com"
	origin = "https://app.example.com"
)

var (
	now     = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	origins = []string{origin}
	appID   = uuid.NewV7()
	userID  = uuid.NewV7()
	session = uuid.NewV7()
)

// register makes a passkey of the authenticator.
func register(t *testing.T, a *passkeytest.Authenticator) *passkey.Passkey {
	t.Helper()
	c := passkey.NewRegistrationChallenge(appID, userID, session, now)
	p, err := c.Register(a.Register(c.CreationOptions(rpID, "Shop", "ada", "", nil, now)), rpID, origins, " Phone ", now)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// use signs in with the authenticator, after change has had its way with the
// answer.
func use(t *testing.T, a *passkeytest.Authenticator, p *passkey.Passkey, change func(map[string]any)) error {
	t.Helper()
	c := passkey.NewSignInChallenge(appID, now)
	data := a.Assert(c.RequestOptions(rpID, now))
	if change != nil {
		var m map[string]any
		if err := json.Unmarshal(data, &m); err != nil {
			t.Fatal(err)
		}
		change(m)
		changed, err := json.Marshal(m)
		if err != nil {
			t.Fatal(err)
		}
		data = changed
	}
	assertion, err := passkey.ParseAssertion(data)
	if err != nil {
		return err
	}
	return p.Use(c, assertion, rpID, origins, now)
}

func TestRegisterAndSignIn(t *testing.T) {
	for name, a := range map[string]*passkeytest.Authenticator{
		"ES256": passkeytest.New(origin), "EdDSA": passkeytest.NewEd25519(origin), "RS256": passkeytest.NewRSA(origin, 2048),
	} {
		p := register(t, a)
		if p.UserID() != userID || p.RPID() != rpID || p.Name() != "Phone" || string(p.CredentialID()) != string(a.ID) ||
			p.LastUsedAt() != nil || !p.CreatedAt().Equal(now) {
			t.Fatalf("%s: got %+v", name, p)
		}
		if err := use(t, a, p, nil); err != nil || p.LastUsedAt() == nil {
			t.Fatalf("%s: %v", name, err)
		}
	}
}

// Everything a response says is checked.
func TestResponsesAreChecked(t *testing.T) {
	for name, spoil := range map[string]func(*passkeytest.Authenticator){
		"another origin":      func(a *passkeytest.Authenticator) { a.Origin = "https://evil.example.org" },
		"a frame elsewhere":   func(a *passkeytest.Authenticator) { a.CrossOrigin = true },
		"another domain":      func(a *passkeytest.Authenticator) { a.RPID = "example.org" },
		"nobody there":        func(a *passkeytest.Authenticator) { a.Flags = 0x04 },
		"an unverified user":  func(a *passkeytest.Authenticator) { a.Flags = 0x01 },
		"extensions not sent": func(a *passkeytest.Authenticator) { a.Flags = 0x85 },
	} {
		a := passkeytest.New(origin)
		p := register(t, a)
		spoil(a)
		if err := use(t, a, p, nil); !errors.Is(err, passkey.ErrInvalid) {
			t.Errorf("signing in with %s: %v", name, err)
		}
		c := passkey.NewRegistrationChallenge(appID, userID, session, now)
		if _, err := c.Register(a.Register(c.CreationOptions(rpID, "Shop", "ada", "", nil, now)), rpID, origins, "", now); !errors.Is(err, passkey.ErrInvalid) {
			t.Errorf("registering with %s: %v", name, err)
		}
	}
	weak := passkeytest.NewRSA(origin, 1024)
	c := passkey.NewRegistrationChallenge(appID, userID, session, now)
	if _, err := c.Register(weak.Register(c.CreationOptions(rpID, "Shop", "ada", "", nil, now)), rpID, origins, "", now); !errors.Is(err, passkey.ErrInvalid) {
		t.Errorf("a weak key: %v", err)
	}

	a := passkeytest.New(origin)
	p := register(t, a)
	field := func(m map[string]any, name, value string) { m["response"].(map[string]any)[name] = value }
	for name, change := range map[string]func(map[string]any){
		"no type":             func(m map[string]any) { delete(m, "type") },
		"no ID":               func(m map[string]any) { m["id"] = "" },
		"another ID":          func(m map[string]any) { m["id"] = "AAAA" },
		"an ID not base64":    func(m map[string]any) { m["id"] = "!" },
		"an ID not a string":  func(m map[string]any) { m["id"] = 7 },
		"another's handle":    func(m map[string]any) { field(m, "userHandle", "AAAA") },
		"no handle":           func(m map[string]any) { field(m, "userHandle", "") },
		"another's signature": func(m map[string]any) { field(m, "signature", "AAAA") },
		"no client data":      func(m map[string]any) { field(m, "clientDataJSON", "") },
		"short auth data":     func(m map[string]any) { field(m, "authenticatorData", "AAAA") },
	} {
		if err := use(t, a, p, change); !errors.Is(err, passkey.ErrInvalid) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

// A challenge is answered in time, by a fresh response.
func TestChallenges(t *testing.T) {
	a := passkeytest.New(origin)
	p := register(t, a)
	asked, other := passkey.NewSignInChallenge(appID, now), passkey.NewSignInChallenge(appID, now)
	assertion, err := passkey.ParseAssertion(a.Assert(asked.RequestOptions(rpID, now)))
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Use(other, assertion, rpID, origins, now); !errors.Is(err, passkey.ErrInvalid) {
		t.Errorf("another challenge: %v", err)
	}
	if err := p.Use(asked, assertion, "example.org", origins, now); !errors.Is(err, passkey.ErrInvalid) {
		t.Errorf("another domain: %v", err)
	}
	if err := p.Use(asked, assertion, rpID, origins, now.Add(passkey.ChallengeLifetime)); !errors.Is(err, passkey.ErrNoChallenge) {
		t.Errorf("late: %v", err)
	}
	c := passkey.NewRegistrationChallenge(appID, userID, session, now)
	offered := a.Register(c.CreationOptions(rpID, "Shop", "ada", "", nil, now))
	if _, err := c.Register(offered, rpID, origins, "", now.Add(passkey.ChallengeLifetime)); !errors.Is(err, passkey.ErrNoChallenge) {
		t.Errorf("late: %v", err)
	}
	_, err = c.Register(offered, rpID, origins, string(make([]rune, 101)), now)
	if _, ok := errors.AsType[*veto.Error](err); !ok {
		t.Errorf("a long name: %v", err)
	}
	_, err = c.Register(offered, rpID, origins, "a\x00b", now)
	if _, ok := errors.AsType[*veto.Error](err); !ok {
		t.Errorf("an unprintable name: %v", err)
	}
	if _, err := c.Register([]byte("{"), rpID, origins, "", now); !errors.Is(err, passkey.ErrInvalid) {
		t.Errorf("not JSON: %v", err)
	}
	if !c.For(userID, session) || c.For(userID, uuid.NewV7()) || c.For(uuid.NewV7(), session) || asked.For(userID, session) {
		t.Error("challenges are not told apart")
	}
}

// A counter that does not move forward shows a copy; most count nothing.
func TestSignatureCounter(t *testing.T) {
	a := passkeytest.New(origin)
	p := register(t, a)
	for _, step := range []struct {
		count uint32
		want  error
	}{{0, nil}, {0, nil}, {5, nil}, {5, passkey.ErrInvalid}, {4, passkey.ErrInvalid}, {0, passkey.ErrInvalid}, {6, nil}} {
		a.Count = step.count
		if err := use(t, a, p, nil); !errors.Is(err, step.want) {
			t.Fatalf("count %d: got %v, want %v", step.count, err, step.want)
		}
	}
	if p.SignCount() != 6 {
		t.Fatalf("kept %d", p.SignCount())
	}
}

func TestOptions(t *testing.T) {
	a := passkeytest.New(origin)
	p := register(t, a)
	c := passkey.NewRegistrationChallenge(appID, userID, session, now)
	got := c.CreationOptions(rpID, "Shop", "ada", "Ada", []*passkey.Passkey{p}, now.Add(time.Minute))
	if got["timeout"] != int64(4*60*1000) || len(got["excludeCredentials"].([]any)) != 1 || got["user"].(map[string]any)["displayName"] != "Ada" {
		t.Fatalf("got %v", got)
	}
	// Another domain's passkeys are no reason to refuse.
	if other := c.CreationOptions("example.org", "Shop", "ada", "", []*passkey.Passkey{p}, now); len(other["excludeCredentials"].([]any)) != 0 {
		t.Fatalf("got %v", other)
	}
	restored := passkey.Restore(p.ID(), p.UserID(), p.RPID(), p.CredentialID(), p.PublicKey(), p.SignCount(), p.Name(), p.CreatedAt(), nil)
	again := passkey.RestoreChallenge(c.ID(), c.AppID(), c.UserID(), c.SessionID(), c.Value(), c.ExpiresAt())
	if restored.ID() != p.ID() || !again.For(userID, session) || again.AppID() != appID || again.ID() != c.ID() {
		t.Fatal("not restored")
	}
}
