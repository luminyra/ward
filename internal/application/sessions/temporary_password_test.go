package sessions_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/user"
)

// A temporary password starts no session: ward's login page gets a token to
// replace it with, and the API a refusal that a wrong password does not get.
func TestTemporaryPasswordStartsNoSession(t *testing.T) {
	f := setup(now)
	kept := links{}
	f.service.Links = &kept
	u := f.users.add("ada@example.test", "", user.Active)
	hash, err := f.hasher.Hash(t.Context(), "given password")
	if err != nil {
		t.Fatal(err)
	}
	if err := u.ChangePassword(hash); err != nil {
		t.Fatal(err)
	}
	u.MakePasswordTemporary()
	c := sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "given password"}

	if _, err := f.service.Login(t.Context(), c); !errors.Is(err, user.ErrPasswordTemporary) {
		t.Fatalf("API: %v", err)
	}
	if len(kept) != 0 {
		t.Fatal("the API was given a token")
	}
	got, err := f.service.Login(sessions.ForSignOn(t.Context()), c)
	if err != nil || got.NewPassword == "" || got.RefreshToken != "" || got.AccessToken != "" {
		t.Fatalf("login page: %+v, %v", got, err)
	}
	if !slices.Equal(kept, links{u.ID()}) || len(f.sessions.byToken) != 0 {
		t.Fatalf("kept %v and %d sessions", kept, len(f.sessions.byToken))
	}
	c.Password = "wrong password"
	if _, err := f.service.Login(t.Context(), c); err == nil || errors.Is(err, user.ErrPasswordTemporary) {
		t.Fatalf("a wrong password: %v", err)
	}
}
