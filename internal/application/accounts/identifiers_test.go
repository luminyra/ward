package accounts_test

import (
	"crypto/sha256"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// reasonsOf returns the field and reason of each violation.
func reasonsOf(err error) []string {
	invalid, ok := errors.AsType[*veto.Error](err)
	if !ok {
		return nil
	}
	var out []string
	for _, v := range invalid.Violations {
		out = append(out, v.Field+":"+v.Reason)
	}
	return out
}

func only(w *world) *user.User {
	for _, u := range w.users {
		return u
	}
	return nil
}

func TestRegisterWithAUsername(t *testing.T) {
	w := newWorld(t)
	if err := w.app.SetSignUp([]user.Kind{user.UsernameKind}); err != nil {
		t.Fatal(err)
	}
	cmd := accounts.Registration{AppID: w.app.ID(), Username: "Ada_Lovelace", Password: "correct horse battery"}
	if err := w.service().Register(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	u := only(w)
	if len(w.users) != 1 || u.Username() != "Ada_Lovelace" || !u.Email().IsZero() || len(w.mail) != 0 || len(w.tokens) != 0 {
		t.Fatalf("got %+v, mail %v", u.Claims(), w.sent())
	}

	// A username is chosen to be seen, so a taken one says so.
	cmd.Username = "ada_lovelace"
	if err := w.service().Register(t.Context(), cmd); !errors.Is(err, user.ErrUsernameTaken) {
		t.Fatalf("got %v, want ErrUsernameTaken", err)
	}

	for name, c := range map[string]struct {
		username, email, password string
		want                      []string
	}{
		"an address where none is wanted": {email: "ada@example.test", password: "correct horse battery", want: []string{"email:SIGN_UP_CLOSED"}},
		"both":                            {username: "grace", email: "grace@example.test", password: "correct horse battery", want: []string{"username:ONE_IDENTIFIER"}},
		"a malformed name":                {username: "1ada", password: "correct horse battery", want: []string{"username:USERNAME"}},
		"the name as password":            {username: "a-rather-long-name", password: "A-Rather-Long-Name", want: []string{"password:PASSWORD_EQUALS_IDENTIFIER"}},
	} {
		err := w.service().Register(t.Context(), accounts.Registration{AppID: w.app.ID(), Username: c.username, Email: c.email, Password: c.password})
		if got := reasonsOf(err); !slices.Equal(got, c.want) {
			t.Errorf("%s: %v, want %v", name, err, c.want)
		}
	}
	if len(w.users) != 1 {
		t.Fatalf("%d users", len(w.users))
	}
}

// signedInByName is a user who has a username and no address.
func (w *world) signedInByName(t *testing.T, username string) session.Identity {
	t.Helper()
	id, err := user.ParseUsername(username)
	if err != nil {
		t.Fatal(err)
	}
	u := user.Restore(uuid.NewV7(), w.app.PoolID(), []user.Claim{{Identifier: id}}, "", "hashed:old password", user.Active, now)
	w.users[u.ID()] = u
	who := session.Identity{AppID: w.app.ID(), UserID: u.ID(), SessionID: uuid.NewV7()}
	w.open[who.SessionID] = session.Restore(who.SessionID, who.AppID, who.UserID, now, now.Add(time.Hour), nil, [sha256.Size]byte{}, now.Add(time.Hour))
	return who
}

func TestSetUsername(t *testing.T) {
	w := newWorld(t)
	_, who := w.signedIn()
	got, err := w.service().SetUsername(t.Context(), who, " countess ", "old password")
	if err != nil || got.Username() != "countess" || w.users[who.UserID].Username() != "countess" {
		t.Fatalf("SetUsername: %v", err)
	}
	if !slices.Equal(w.happened(), []activity.Kind{activity.UsernameChanged}) {
		t.Fatalf("recorded %v", w.happened())
	}
	if _, err := w.service().SetUsername(t.Context(), who, "lovelace", "wrong password"); !errors.Is(err, user.ErrWrongPassword) {
		t.Fatalf("got %v, want ErrWrongPassword", err)
	}
	// A name is shown to others, so it cannot be the password.
	if _, err := w.service().SetUsername(t.Context(), who, "Old-Password-9", "old-password-9"); !slices.Equal(reasonsOf(err), []string{"username:EQUALS_PASSWORD"}) {
		t.Fatalf("the password as name: %v", err)
	}
	if _, err := w.service().SetUsername(t.Context(), who, "x", ""); !slices.Equal(reasonsOf(err), []string{"username:USERNAME", "password:REQUIRED"}) {
		t.Fatalf("invalid fields: %v", err)
	}
	w.signedInByName(t, "lovelace")
	if _, err := w.service().SetUsername(t.Context(), who, "Lovelace", "old password"); !errors.Is(err, user.ErrUsernameTaken) {
		t.Fatalf("got %v, want ErrUsernameTaken", err)
	}
	if w.users[who.UserID].Username() != "countess" {
		t.Fatal("a refused name replaced the old one")
	}
}

func TestAccountWithoutAnAddress(t *testing.T) {
	w := newWorld(t)
	who := w.signedInByName(t, "countess")
	w.mail = nil
	// There is nowhere to send a notice of the change.
	if err := w.service().ChangePassword(t.Context(), who, accounts.PasswordChange{Current: "old password", New: "a much longer password"}); err != nil {
		t.Fatal(err)
	}
	if len(w.mail) != 0 {
		t.Fatalf("mailed %v", w.sent())
	}
	same := accounts.EmailChange{NewEmail: "Countess@example.test", Password: "countess@example.test"}
	if err := w.service().ChangeEmail(t.Context(), who, same); !slices.Equal(reasonsOf(err), []string{"new_email:EQUALS_PASSWORD"}) {
		t.Fatalf("the password as address: %v", err)
	}
	// A first address is proven like any new one, with no former one to warn.
	change := accounts.EmailChange{NewEmail: "countess@example.test", Password: "a much longer password"}
	if err := w.service().ChangeEmail(t.Context(), who, change); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(w.sent(), []string{"change_email countess@example.test"}) {
		t.Fatalf("mailed %v", w.sent())
	}
	if err := w.service().ConfirmEmailChange(t.Context(), mailed(w, tokenOf(t, w.mail[0].Link), "a much longer password")); err != nil {
		t.Fatal(err)
	}
	got := w.users[who.UserID]
	if got.Email().String() != "countess@example.test" || !got.EmailVerified() || got.Username() != "countess" || len(w.mail) != 1 {
		t.Fatalf("got %+v, mail %v", got.Claims(), w.sent())
	}
}

func TestOperatorCreatesUsersByAnyIdentifier(t *testing.T) {
	w := newWorld(t)
	o := w.operator()
	ctx := t.Context()
	u, err := o.Create(ctx, accounts.NewUser{AppID: w.app.ID(), Username: "countess", Phone: "+8613800138000", PhoneVerified: true, PasswordHash: "hashed:x"})
	if err != nil || !u.Email().IsZero() || u.Username() != "countess" || !u.PhoneVerified() {
		t.Fatalf("create: %v", err)
	}
	for _, named := range []string{"COUNTESS", "+8613800138000"} {
		found, _, err := o.List(ctx, accounts.UserQuery{AppID: w.app.ID(), Identifier: named})
		if err != nil || len(found) != 1 || found[0].ID() != u.ID() {
			t.Fatalf("list %s: %v", named, err)
		}
	}
	if _, _, err := o.List(ctx, accounts.UserQuery{AppID: w.app.ID(), Identifier: "?"}); !slices.Equal(reasonsOf(err), []string{"identifier:USERNAME"}) {
		t.Fatalf("list by nonsense: %v", err)
	}
	if _, err := o.Create(ctx, accounts.NewUser{AppID: w.app.ID(), Phone: "+8613800138000", PasswordHash: "hashed:x"}); !errors.Is(err, user.ErrPhoneTaken) {
		t.Fatalf("got %v, want ErrPhoneTaken", err)
	}
	for want, n := range map[string]accounts.NewUser{
		"email:REQUIRED":         {},
		"phone:PHONE":            {Phone: "13800138000", PasswordHash: "hashed:x"},
		"password_hash:REQUIRED": {Username: "ghost"},
	} {
		n.AppID = w.app.ID()
		if _, err := o.Create(ctx, n); !slices.Equal(reasonsOf(err), []string{want}) {
			t.Fatalf("got %v, want %s", err, want)
		}
	}
}
