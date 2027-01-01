package sessions_test

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestAppsOfOnePoolShareAccounts(t *testing.T) {
	f := setup(now)
	f.policy = session.LoginPolicy{MaxSessions: 1}
	ada := f.users.add("ada@example.test", "hashed:pw", user.Active)
	name, err := user.ParseUsername("countess")
	if err != nil {
		t.Fatal(err)
	}
	if err := ada.SetUsername(name, user.UsernamePolicy{}, now); err != nil {
		t.Fatal(err)
	}
	issued := &claims{}
	f.service.Issuer = issued

	here, _, err := f.signIn(t, session.Device{})
	if err != nil {
		t.Fatal(err)
	}
	tokens, err := f.service.Login(t.Context(), sessions.Credentials{AppID: sharedID, Identifier: "COUNTESS", Password: "pw"})
	if err != nil {
		t.Fatalf("by username, in the app that shares the pool: %v", err)
	}
	got := issued.issued[1]
	if got.AppID != sharedID || got.UserID != ada.ID() || got.Username != "countess" || got.Email != "ada@example.test" {
		t.Fatalf("claims %+v", got)
	}
	if tokens.RefreshToken == "" || here.EndedAt() != nil {
		t.Fatal("an app's login policy ended a session of another app")
	}

	// An app with users of its own does not know her.
	_, err = f.service.Login(t.Context(), sessions.Credentials{AppID: otherID, Identifier: "countess", Password: "pw"})
	if !errors.Is(err, session.ErrInvalidCredentials) {
		t.Fatalf("got %v, want ErrInvalidCredentials", err)
	}
}

// keyed records what the tries are counted against.
type keyed struct{ got []string }

func (k *keyed) Allow(_ context.Context, _ *app.App, id user.Identifier) error {
	k.got = append(k.got, id.String())
	return nil
}

// Each identifier of an account spends the account's tries, not its own.
func TestTriesCountAgainstTheAccount(t *testing.T) {
	f := setup(now)
	ada := f.users.add("ada@example.test", "hashed:pw", user.Active)
	name, _ := user.ParseUsername("countess")
	if err := ada.SetUsername(name, user.UsernamePolicy{}, now); err != nil {
		t.Fatal(err)
	}
	counted := &keyed{}
	f.service.Throttle = counted
	for _, typed := range []string{"countess", "ADA@example.test", "nobody"} {
		_, _ = f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: typed, Password: "wrong"})
	}
	if want := []string{"ada@example.test", "ada@example.test", "nobody"}; !slices.Equal(counted.got, want) {
		t.Fatalf("counted %v, want %v", counted.got, want)
	}
}
