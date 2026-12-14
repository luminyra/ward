package sessions_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestSignInWithIdentity(t *testing.T) {
	f := setup(now)
	ada := identity.External{Provider: "google", Issuer: "https://accounts.google.com", Subject: "ada", Email: "ada@example.test", EmailVerified: true, Name: "Ada"}
	signIn := func(e identity.External) (sessions.Tokens, error) {
		return f.service.SignInWithIdentity(t.Context(), sessions.IdentityCredentials{AppID: appID, Identity: e})
	}
	if _, err := f.service.SignInWithIdentity(t.Context(), sessions.IdentityCredentials{AppID: appID, Identity: ada, ExistingOnly: true}); !errors.Is(err, sessions.ErrNotLinked) {
		t.Fatalf("made an account while connecting: %v", err)
	}
	tokens, err := signIn(ada)
	if err != nil || tokens.AccessToken == "" {
		t.Fatalf("got %+v, %v", tokens, err)
	}
	if got := f.history.kinds(); !slices.Equal(got, []activity.Kind{activity.Registered, activity.SignedIn}) {
		t.Fatalf("recorded %v", got)
	}
	if _, err := signIn(ada); err != nil || len(f.users) != 1 {
		t.Fatalf("again: %v, %d users", err, len(f.users))
	}

	// An account that has the address is not given to the identity, nor is one
	// made for an address the provider does not vouch for.
	f.users.add("grace@example.test", "hashed:correct horse battery", user.Active)
	for name, e := range map[string]identity.External{
		"a taken address": {Issuer: ada.Issuer, Subject: "grace", Email: "grace@example.test", EmailVerified: true},
		"unverified":      {Issuer: ada.Issuer, Subject: "eve", Email: "eve@example.test"},
		"no address":      {Issuer: ada.Issuer, Subject: "eve", EmailVerified: true},
	} {
		if _, err := signIn(e); !errors.Is(err, sessions.ErrNotLinked) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(f.links.Identities) != 1 {
		t.Fatalf("linked %d identities", len(f.links.Identities))
	}

	for _, held := range f.users {
		held.Disable()
	}
	if _, err := signIn(ada); !errors.Is(err, session.ErrInvalidCredentials) {
		t.Errorf("a disabled account: %v", err)
	}
	f.links.Err = errors.New("database down")
	if _, err := signIn(ada); !errors.Is(err, f.links.Err) {
		t.Errorf("got %v", err)
	}
}
