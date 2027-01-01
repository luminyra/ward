package accounts_test

import (
	"crypto/sha256"
	"errors"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// signedIn registers ada, whose password is "old password", and returns her
// with one of her sessions.
func (w *world) signedIn() (*user.User, session.Identity) {
	u := w.register("ada@example.test", user.Active, true)
	who := session.Identity{AppID: w.app.ID(), UserID: u.ID(), SessionID: uuid.NewV7()}
	w.open[who.SessionID] = session.Restore(who.SessionID, who.AppID, who.UserID, now, now.Add(time.Hour), nil, [sha256.Size]byte{}, now.Add(time.Hour))
	return u, who
}

// issue mails ada a token for purpose.
func (w *world) issue(t *testing.T, purpose user.Purpose) string {
	t.Helper()
	tok, plain := user.IssueLinkToken(w.ada().ID(), purpose, now)
	if err := (tokens{w}).Replace(t.Context(), tok); err != nil {
		t.Fatal(err)
	}
	return plain
}

// ada returns the user with ada's address, or nil.
func (w *world) ada() *user.User {
	u, err := users{w}.Find(w.t.Context(), w.app.PoolID(), user.RestoreEmail("ada@example.test").Identifier())
	if err != nil {
		return nil
	}
	return u
}

// sent returns the templates and recipients of the mail so far.
func (w *world) sent() []string {
	var sent []string
	for _, m := range w.mail {
		sent = append(sent, string(m.Template)+" "+m.To)
	}
	return sent
}

// tokenOf returns the token a mailed link carries.
func tokenOf(t *testing.T, link string) string {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil || u.Query().Get("token") == "" {
		t.Fatalf("mail link %q has no token", link)
	}
	return u.Query().Get("token")
}

func violations(err error) []string {
	ve, ok := errors.AsType[*veto.Error](err)
	if !ok {
		return nil
	}
	var fields []string
	for _, v := range ve.Violations {
		fields = append(fields, v.Field)
	}
	return fields
}

func TestProfile(t *testing.T) {
	w := newWorld(t)
	_, who := w.signedIn()
	s := w.service()
	got, err := s.Profile(t.Context(), who)
	if err != nil || got.ID() != who.UserID {
		t.Fatalf("profile: %v", err)
	}
	update := func(name, picture *string) (*user.User, error) {
		return s.UpdateProfile(t.Context(), who, accounts.ProfileChange{DisplayName: name, Picture: picture})
	}
	renamed, err := update(new("  Ada "), nil)
	if err != nil || renamed.DisplayName() != "Ada" || w.users[who.UserID].DisplayName() != "Ada" {
		t.Fatalf("rename: %v", err)
	}
	// Each changes alone, and empty clears it.
	if got, err := update(nil, new("ada/1.png")); err != nil || got.Picture() != "ada/1.png" || got.DisplayName() != "Ada" {
		t.Fatalf("a picture: %v", err)
	}
	if got, err := update(new(""), nil); err != nil || got.Picture() != "ada/1.png" || got.DisplayName() != "" {
		t.Fatalf("no name: %v", err)
	}
	if got, err := update(new("Ada"), new("")); err != nil || got.Picture() != "" || got.DisplayName() != "Ada" {
		t.Fatalf("no picture: %v", err)
	}
	if _, err := update(new("a\x00b"), new("http://example.test/a.png")); !slices.Equal(violations(err), []string{"display_name", "picture"}) {
		t.Fatalf("got %v, want violations of both", err)
	}
	if u := w.users[who.UserID]; u.DisplayName() != "Ada" || u.Picture() != "" {
		t.Fatal("a refused profile was stored")
	}
	if _, err := s.UpdateProfile(t.Context(), session.Identity{UserID: uuid.NewV7()}, accounts.ProfileChange{}); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("an unknown user: %v", err)
	}
}

func TestChangePassword(t *testing.T) {
	change := accounts.PasswordChange{Current: "old password", New: "correct horse battery"}

	w := newWorld(t)
	ada, who := w.signedIn()
	w.issue(t, user.ChangeEmail)
	if err := w.service().ChangePassword(t.Context(), who, change); err != nil {
		t.Fatal(err)
	}
	if w.users[ada.ID()].PasswordHash() != "hashed:correct horse battery" || w.hashedInTx {
		t.Fatal("the password was not replaced, or was hashed holding the lock")
	}
	if !slices.Equal(w.ended, []uuid.UUID{ada.ID()}) || w.kept != who.SessionID || w.reason != session.PasswordChanged || len(w.tokens) != 0 {
		t.Fatalf("other sessions and links: ended %v keeping %v for %q, %d links", w.ended, w.kept, w.reason, len(w.tokens))
	}
	if !slices.Equal(w.sent(), []string{"password_changed ada@example.test"}) || !slices.Equal(w.guessed, []string{"ada@example.test"}) {
		t.Fatalf("mail %v, guesses %v", w.sent(), w.guessed)
	}

	w = newWorld(t)
	_, who = w.signedIn()
	err := w.service().ChangePassword(t.Context(), who, accounts.PasswordChange{New: "short"})
	if !slices.Equal(violations(err), []string{"current_password", "new_password"}) || len(w.guessed) != 0 {
		t.Fatalf("got %v", err)
	}
	wrong := accounts.PasswordChange{Current: "not it", New: change.New}
	if err := w.service().ChangePassword(t.Context(), who, wrong); !errors.Is(err, user.ErrWrongPassword) || w.hashes != 0 {
		t.Fatalf("got %v", err)
	}
	// A reset that commits while the password is checked wins.
	w.onHash = func() {
		w.onHash = nil
		c := *w.users[who.UserID]
		_ = c.ChangePassword("hashed:reset password")
		w.users[who.UserID] = &c
	}
	if err := w.service().ChangePassword(t.Context(), who, change); !errors.Is(err, user.ErrWrongPassword) {
		t.Fatalf("got %v", err)
	}
	if w.users[who.UserID].PasswordHash() != "hashed:reset password" || len(w.mail) != 0 {
		t.Fatal("the change overwrote a reset")
	}

	for _, fails := range []string{"guesses", "verify", "hash", "sessions", "tokens.delete", "apps.get", "mail"} {
		w := newWorld(t)
		ada, who := w.signedIn()
		w.fail[fails] = errors.New("broken")
		if err := w.service().ChangePassword(t.Context(), who, change); err == nil {
			t.Errorf("%s: the failure was hidden", fails)
		}
		if w.users[ada.ID()].PasswordHash() != "hashed:old password" {
			t.Errorf("%s: a failed change stuck", fails)
		}
	}
	w = newWorld(t)
	gone := session.Identity{AppID: w.app.ID(), UserID: uuid.NewV7()}
	if err := w.service().ChangePassword(t.Context(), gone, change); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestChangeEmail(t *testing.T) {
	change := accounts.EmailChange{NewEmail: "countess@example.test", Password: "old password"}
	w := newWorld(t)
	_, who := w.signedIn()
	if err := w.service().ChangeEmail(t.Context(), who, change); err != nil {
		t.Fatal(err)
	}
	want := []string{"change_email countess@example.test", "email_change_requested ada@example.test"}
	if !slices.Equal(w.sent(), want) || w.mail[1].NewEmail != "countess@example.test" || w.ada() == nil {
		t.Fatalf("mail %v", w.sent())
	}
	if !slices.Equal(w.throttled, []string{"countess@example.test"}) || !slices.Equal(w.guessed, []string{"ada@example.test"}) {
		t.Fatalf("throttled %v, guessed %v", w.throttled, w.guessed)
	}

	// An address with an account looks the same to the caller; its owner is
	// told, and no link is sent.
	w = newWorld(t)
	_, who = w.signedIn()
	w.register("countess@example.test", user.Active, true)
	if err := w.service().ChangeEmail(t.Context(), who, change); err != nil {
		t.Fatal(err)
	}
	want = []string{"account_exists countess@example.test", "email_change_requested ada@example.test"}
	if !slices.Equal(w.sent(), want) || w.mail[0].Link != "" {
		t.Fatalf("mail %v, link %q", w.sent(), w.mail[0].Link)
	}

	w = newWorld(t)
	_, who = w.signedIn()
	for name, c := range map[string]struct {
		change accounts.EmailChange
		fields []string
	}{
		"nothing":      {accounts.EmailChange{}, []string{"new_email", "password"}},
		"same address": {accounts.EmailChange{NewEmail: "ADA@example.test", Password: "old password"}, []string{"new_email"}},
	} {
		if err := w.service().ChangeEmail(t.Context(), who, c.change); !slices.Equal(violations(err), c.fields) {
			t.Errorf("%s: got %v", name, violations(err))
		}
	}
	if err := w.service().ChangeEmail(t.Context(), who, accounts.EmailChange{NewEmail: change.NewEmail, Password: "no"}); !errors.Is(err, user.ErrWrongPassword) {
		t.Fatalf("got %v", err)
	}
	if len(w.mail) != 0 {
		t.Fatalf("refused changes sent %v", w.sent())
	}

	for _, fails := range []string{"apps.get", "throttle", "guesses", "users.find", "mail"} {
		w := newWorld(t)
		_, who := w.signedIn()
		w.fail[fails] = errors.New("broken")
		if err := w.service().ChangeEmail(t.Context(), who, change); err == nil {
			t.Errorf("%s: the failure was hidden", fails)
		}
		if len(w.tokens) != 0 || len(w.mail) != 0 {
			t.Errorf("%s: a failed request left a link or mail", fails)
		}
	}

	w = newWorld(t)
	_, who = w.signedIn()
	w.app = app.Restore(w.app.ID(), "Shop", nil, app.EmailLinks{}, now)
	if err := w.service().ChangeEmail(t.Context(), who, change); !errors.Is(err, app.ErrNoEmailChange) {
		t.Fatalf("got %v", err)
	}
	gone := session.Identity{AppID: w.app.ID(), UserID: uuid.NewV7()}
	if err := w.service().ChangeEmail(t.Context(), gone, change); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func mailed(w *world, token, password string) accounts.MailedLink {
	return accounts.MailedLink{AppID: w.app.ID(), Token: token, Password: password}
}

func TestConfirmEmailChange(t *testing.T) {
	request := func(t *testing.T) (*world, session.Identity, string) {
		w := newWorld(t)
		_, who := w.signedIn()
		if err := w.service().ChangeEmail(t.Context(), who, accounts.EmailChange{
			NewEmail: "countess@example.test", Password: "old password",
		}); err != nil {
			t.Fatal(err)
		}
		link := w.mail[0].Link
		w.mail = nil
		return w, who, tokenOf(t, link)
	}

	w, who, plain := request(t)
	w.issue(t, user.ResetPassword)
	if err := w.service().ConfirmEmailChange(t.Context(), mailed(w, plain, "old password")); err != nil {
		t.Fatal(err)
	}
	got := w.users[who.UserID]
	if got.Email().String() != "countess@example.test" || !got.EmailVerified() || len(w.tokens) != 0 || len(w.ended) != 0 {
		t.Fatalf("got %s; %d links left, sessions ended %v", got.Email(), len(w.tokens), w.ended)
	}
	if !slices.Equal(w.sent(), []string{"email_changed ada@example.test"}) || w.mail[0].NewEmail != "countess@example.test" {
		t.Fatalf("mail %v", w.sent())
	}
	if err := w.service().ConfirmEmailChange(t.Context(), mailed(w, plain, "old password")); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatal("a link worked twice")
	}

	w, _, plain = request(t)
	w.register("countess@example.test", user.Active, true)
	if err := w.service().ConfirmEmailChange(t.Context(), mailed(w, plain, "old password")); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatalf("got %v for an address taken meanwhile", err)
	}
	if w.ada() == nil || len(w.mail) != 0 {
		t.Fatal("a failed confirmation changed something")
	}

	for _, fails := range []string{"tokens.delete", "apps.get", "mail"} {
		w, _, plain := request(t)
		w.fail[fails] = errors.New("broken")
		if err := w.service().ConfirmEmailChange(t.Context(), mailed(w, plain, "old password")); err == nil {
			t.Errorf("%s: the failure was hidden", fails)
		}
		if w.ada() == nil || len(w.tokens) != 1 {
			t.Errorf("%s: a failed confirmation changed something", fails)
		}
	}
}

// The link reaches whoever has the new address, who may not be the user that
// asked: only that user moves the account.
func TestConfirmEmailChangeTakesTheUserWhoAsked(t *testing.T) {
	w := newWorld(t)
	ada, who := w.signedIn()
	if err := w.service().ChangeEmail(t.Context(), who, accounts.EmailChange{NewEmail: "countess@example.test", Password: "old password"}); err != nil {
		t.Fatal(err)
	}
	plain := tokenOf(t, w.mail[0].Link)
	other := mailed(w, plain, "")
	other.SignedInAs = uuid.NewV7()
	for name, l := range map[string]accounts.MailedLink{"the link alone": mailed(w, plain, ""), "another's session": other} {
		if err := w.service().ConfirmEmailChange(t.Context(), l); !slices.Equal(reasonsOf(err), []string{"password:REQUIRED"}) {
			t.Errorf("%s: got %v", name, err)
		}
	}
	if err := w.service().ConfirmEmailChange(t.Context(), mailed(w, plain, "wrong")); !errors.Is(err, user.ErrWrongPassword) {
		t.Errorf("a wrong password: got %v", err)
	}
	stranger := session.Identity{AppID: w.app.ID(), UserID: uuid.NewV7()}
	if err := w.service().ConfirmOwnEmailChange(t.Context(), stranger, plain); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Errorf("a stranger's session: got %v", err)
	}
	// An account without a password has its session to show.
	bare := user.Restore(ada.ID(), ada.PoolID(), ada.Claims(), "", "", user.Active, now)
	w.users[ada.ID()] = bare
	if err := w.service().ConfirmEmailChange(t.Context(), mailed(w, plain, "")); !errors.Is(err, session.ErrReauthenticate) {
		t.Errorf("without a password: got %v", err)
	}
	if w.ada() == nil || len(w.tokens) != 1 {
		t.Fatal("a refused link moved the account or was used up")
	}
	if err := w.service().ConfirmOwnEmailChange(t.Context(), who, plain); err != nil {
		t.Fatal(err)
	}
	if got := w.users[ada.ID()]; got.Email().String() != "countess@example.test" || !got.EmailVerified() {
		t.Fatalf("got %+v", got.Claims())
	}
	if err := w.service().ConfirmOwnEmailChange(t.Context(), who, plain); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatalf("a link worked twice: %v", err)
	}
}

func TestDelete(t *testing.T) {
	w := newWorld(t)
	_, who := w.signedIn()
	w.issue(t, user.ResetPassword)
	if err := w.service().Delete(t.Context(), who, "old password"); err != nil {
		t.Fatal(err)
	}
	if len(w.users) != 0 || len(w.tokens) != 0 || !slices.Equal(w.sent(), []string{"account_deleted ada@example.test"}) {
		t.Fatalf("%d users, mail %v", len(w.users), w.sent())
	}
	if len(w.ended) != 1 || w.kept != (uuid.UUID{}) || w.reason != session.UserDeleted {
		t.Fatalf("deleting ended %v keeping %v for %q", w.ended, w.kept, w.reason)
	}

	w = newWorld(t)
	_, who = w.signedIn()
	if err := w.service().Delete(t.Context(), who, ""); !slices.Equal(violations(err), []string{"password"}) {
		t.Fatalf("got %v", err)
	}
	if err := w.service().Delete(t.Context(), who, "no"); !errors.Is(err, user.ErrWrongPassword) {
		t.Fatalf("got %v", err)
	}
	for _, fails := range []string{"guesses", "apps.get", "mail", "sessions"} {
		w.fail = map[string]error{fails: errors.New("broken")}
		if err := w.service().Delete(t.Context(), who, "old password"); err == nil || len(w.users) != 1 {
			t.Errorf("%s: %v, %d users", fails, err, len(w.users))
		}
	}
	if err := w.service().Delete(t.Context(), session.Identity{UserID: uuid.NewV7()}, "x"); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("got %v", err)
	}
}

func TestOperatorUpdatesUsers(t *testing.T) {
	w := newWorld(t)
	o, ctx, appID := w.operator(), t.Context(), w.app.ID()
	ada, err := o.Create(ctx, accounts.NewUser{AppID: appID, Email: "ada@example.test", DisplayName: "Ada", Picture: "https://example.test/ada.png"})
	if err != nil || ada.Picture() != "https://example.test/ada.png" {
		t.Fatalf("created: %v", err)
	}
	if _, err := o.Create(ctx, accounts.NewUser{AppID: appID, Email: "nope", Picture: "../ada.png"}); !slices.Equal(violations(err), []string{"email", "picture"}) {
		t.Fatalf("got %v", err)
	}
	got, err := o.Update(ctx, appID, ada.ID(), accounts.ProfileChange{Picture: new("ada/2.png")})
	if err != nil || got.Picture() != "ada/2.png" || got.DisplayName() != "Ada" {
		t.Fatalf("updated: %v", err)
	}
	if _, err := o.Update(ctx, appID, ada.ID(), accounts.ProfileChange{Picture: new("a b")}); !slices.Equal(violations(err), []string{"picture"}) {
		t.Fatalf("got %v", err)
	}
	if _, err := o.Update(ctx, w.other.ID(), ada.ID(), accounts.ProfileChange{Picture: new("")}); !errors.Is(err, user.ErrNotFound) || ada.Picture() == "" {
		t.Fatalf("from an app of another pool: %v", err)
	}
}

func TestOperatorCreatesUsers(t *testing.T) {
	w := newWorld(t)
	o, ctx, appID := w.operator(), t.Context(), w.app.ID()

	moved, err := o.Create(ctx, accounts.NewUser{AppID: appID, Email: "ada@example.test", DisplayName: " Ada ", EmailVerified: true, PasswordHash: "hashed:old password"})
	if err != nil || moved.DisplayName() != "Ada" || !moved.EmailVerified() || !moved.CanSignIn() || moved.PasswordHash() != "hashed:old password" {
		t.Fatalf("got %+v, %v", moved, err)
	}
	bare, err := o.Create(ctx, accounts.NewUser{AppID: appID, Email: "bob@example.test"})
	if err != nil || bare.EmailVerified() || bare.PasswordHash() != "" || w.users[bare.ID()] == nil {
		t.Fatalf("without a password: %+v, %v", bare, err)
	}
	if len(w.mail) != 0 || !slices.Equal(w.happened(), []activity.Kind{activity.Created, activity.Created}) {
		t.Fatalf("mailed %d, recorded %v", len(w.mail), w.happened())
	}

	if _, err := o.Create(ctx, accounts.NewUser{AppID: appID, Email: "ADA@example.test"}); !errors.Is(err, user.ErrEmailTaken) {
		t.Fatalf("a taken address: %v", err)
	}
	if _, err := o.Create(ctx, accounts.NewUser{AppID: uuid.NewV7(), Email: "cat@example.test"}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("an unknown app: %v", err)
	}
	_, err = o.Create(ctx, accounts.NewUser{AppID: appID, Email: "not an address", PasswordHash: "plain text"})
	if got := violations(err); !slices.Equal(got, []string{"email", "password_hash"}) {
		t.Fatalf("violations of %v: %v", got, err)
	}
	_, err = o.Create(ctx, accounts.NewUser{AppID: appID, Email: "cat@example.test", DisplayName: strings.Repeat("a", 101)})
	if got := violations(err); !slices.Equal(got, []string{"display_name"}) {
		t.Fatalf("violations of %v: %v", got, err)
	}
	w.fail = map[string]error{"events": errors.New("broken")}
	if _, err := o.Create(ctx, accounts.NewUser{AppID: appID, Email: "cat@example.test"}); err == nil || len(w.users) != 2 {
		t.Fatalf("a failed record left %d users: %v", len(w.users), err)
	}
}

func TestOperatorSetsPasswords(t *testing.T) {
	w := newWorld(t)
	o, ctx, appID := w.operator(), t.Context(), w.app.ID()
	const chosen = "a fine new password"

	bob, err := o.Create(ctx, accounts.NewUser{AppID: appID, Username: "bob", Password: chosen})
	if err != nil || bob.PasswordHash() != "hashed:"+chosen {
		t.Fatalf("create: %v", err)
	}
	_, err = o.Create(ctx, accounts.NewUser{AppID: appID, Email: "nowhere", Password: "short"})
	if got := violations(err); !slices.Equal(got, []string{"email", "password"}) {
		t.Errorf("violations of %v: %v", got, err)
	}
	_, err = o.Create(ctx, accounts.NewUser{AppID: appID, Username: "cat", Password: chosen, PasswordHash: "hashed:x"})
	if got := violations(err); !slices.Equal(got, []string{"password"}) {
		t.Errorf("violations of %v: %v", got, err)
	}
	if len(w.mail) != 0 {
		t.Errorf("creating mailed %d", len(w.mail))
	}
	if _, err := o.SetPassword(ctx, appID, bob.ID(), chosen+"!"); err != nil || len(w.mail) != 0 {
		t.Fatalf("a user without an address: %v, %d mails", err, len(w.mail))
	}

	ada := w.register("ada@example.test", user.Active, true)
	w.issue(t, user.ResetPassword)
	w.ended = nil
	if _, err := o.SetPassword(ctx, appID, ada.ID(), chosen); err != nil || w.users[ada.ID()].PasswordHash() != "hashed:"+chosen {
		t.Fatalf("set: %v", err)
	}
	if !slices.Equal(w.ended, []uuid.UUID{ada.ID()}) || w.reason != session.PasswordReset || len(w.tokens) != 0 || len(w.mail) != 1 {
		t.Errorf("ended %v for %q, %d links, %d mails", w.ended, w.reason, len(w.tokens), len(w.mail))
	}
	if w.hashedInTx {
		t.Error("hashed in the transaction")
	}
	for name, tc := range map[string]struct {
		app, user uuid.UUID
		password  string
		is        error
	}{
		"another pool": {w.other.ID(), ada.ID(), chosen, user.ErrNotFound},
		"no such user": {appID, uuid.NewV7(), chosen, user.ErrNotFound},
		"no such app":  {uuid.NewV7(), ada.ID(), chosen, app.ErrNotFound},
	} {
		if _, err := o.SetPassword(ctx, tc.app, tc.user, tc.password); !errors.Is(err, tc.is) {
			t.Errorf("%s: %v", name, err)
		}
	}
	_, err = o.SetPassword(ctx, appID, ada.ID(), "short")
	if got := violations(err); !slices.Equal(got, []string{"password"}) {
		t.Errorf("violations of %v: %v", got, err)
	}
	for _, fails := range []string{"hash", "sessions", "events", "mail"} {
		w.fail = map[string]error{fails: errors.New("broken")}
		if _, err := o.SetPassword(ctx, appID, ada.ID(), "another fine password"); err == nil || w.users[ada.ID()].PasswordHash() != "hashed:"+chosen {
			t.Errorf("%s: %v", fails, err)
		}
	}
}

func TestOperator(t *testing.T) {
	w := newWorld(t)
	ada := w.register("ada@example.test", user.Active, true)
	w.register("bob@example.test", user.Active, false)
	w.register("cat@example.test", user.Active, false)
	o, ctx, appID := w.operator(), t.Context(), w.app.ID()

	first, next, err := o.List(ctx, accounts.UserQuery{AppID: appID, Size: 2})
	if err != nil || len(first) != 2 || next != first[1].ID() {
		t.Fatalf("first page: %v", err)
	}
	rest, last, err := o.List(ctx, accounts.UserQuery{AppID: appID, Size: 2, After: next})
	if err != nil || len(rest) != 1 || last != (uuid.UUID{}) {
		t.Fatalf("last page: %v", err)
	}
	if all, _, err := o.List(ctx, accounts.UserQuery{AppID: appID, Size: 1000}); err != nil || len(all) != 3 {
		t.Fatalf("a large page: %v", err)
	}
	if found, _, err := o.List(ctx, accounts.UserQuery{AppID: appID, Identifier: "ADA@example.test"}); err != nil || len(found) != 1 || found[0].ID() != ada.ID() {
		t.Fatalf("by address: %v", err)
	}
	if _, _, err := o.List(ctx, accounts.UserQuery{AppID: uuid.NewV7()}); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("got %v", err)
	}

	w.issue(t, user.ResetPassword)
	off, err := o.Disable(ctx, appID, ada.ID(), user.Disabling{})
	if err != nil || off.CanSignIn() || w.users[ada.ID()].CanSignIn() {
		t.Fatalf("disable: %v", err)
	}
	if !slices.Equal(w.ended, []uuid.UUID{ada.ID()}) || w.kept != (uuid.UUID{}) || w.reason != session.UserDisabled || len(w.tokens) != 0 {
		t.Fatal("disabling left sessions or links")
	}
	if on, err := o.Enable(ctx, appID, ada.ID()); err != nil || !on.CanSignIn() {
		t.Fatalf("enable: %v", err)
	}

	for name, call := range map[string]func() error{
		"Get":     func() error { _, err := o.Get(ctx, w.other.ID(), ada.ID()); return err },
		"Disable": func() error { _, err := o.Disable(ctx, w.other.ID(), ada.ID(), user.Disabling{}); return err },
		"Enable":  func() error { _, err := o.Enable(ctx, appID, uuid.NewV7()); return err },
		"Delete":  func() error { return o.Delete(ctx, w.other.ID(), ada.ID()) },
	} {
		if err := call(); !errors.Is(err, user.ErrNotFound) {
			t.Errorf("%s of a user the app does not have: %v", name, err)
		}
	}
	if !w.users[ada.ID()].CanSignIn() {
		t.Fatal("another app disabled the user")
	}

	for _, fails := range []string{"sessions", "tokens.delete"} {
		w.fail = map[string]error{fails: errors.New("broken")}
		if _, err := o.Disable(ctx, appID, ada.ID(), user.Disabling{}); err == nil || !w.users[ada.ID()].CanSignIn() {
			t.Errorf("%s: %v", fails, err)
		}
	}
	w.fail = map[string]error{"users.list": errors.New("broken")}
	if _, _, err := o.List(ctx, accounts.UserQuery{AppID: appID}); err == nil {
		t.Fatal("a list failure was hidden")
	}

	w.ended = nil
	if err := o.Delete(ctx, appID, ada.ID()); err != nil || w.users[ada.ID()] != nil {
		t.Fatalf("delete: %v", err)
	}
	if !slices.Equal(w.ended, []uuid.UUID{ada.ID()}) || w.reason != session.UserDeleted {
		t.Fatalf("deleting ended %v for %q", w.ended, w.reason)
	}
}

// A new request voids the link of an earlier one, whether or not the new
// address has an account; otherwise trying the earlier link would tell.
func TestChangeEmailVoidsTheEarlierLinkEitherWay(t *testing.T) {
	for name, taken := range map[string]bool{"a free address": false, "a taken address": true} {
		w := newWorld(t)
		_, who := w.signedIn()
		if taken {
			w.register("second@example.test", user.Active, true)
		}
		request := func(address string) {
			t.Helper()
			err := w.service().ChangeEmail(t.Context(), who, accounts.EmailChange{NewEmail: address, Password: "old password"})
			if err != nil {
				t.Fatal(err)
			}
		}
		request("first@example.test")
		earlier := tokenOf(t, w.mail[0].Link)
		request("second@example.test")
		if err := w.service().ConfirmEmailChange(t.Context(), mailed(w, earlier, "old password")); !errors.Is(err, user.ErrInvalidLinkToken) {
			t.Errorf("%s: the earlier link still answers %v", name, err)
		}
	}
}

// What happens to an account while its password is checked stops the change.
func TestChangesLoseToADisableOrASignOutMadeMeanwhile(t *testing.T) {
	changes := map[string]func(s *accounts.Service, who session.Identity) error{
		"password": func(s *accounts.Service, who session.Identity) error {
			return s.ChangePassword(t.Context(), who, accounts.PasswordChange{Current: "old password", New: "correct horse battery"})
		},
		"email": func(s *accounts.Service, who session.Identity) error {
			return s.ChangeEmail(t.Context(), who, accounts.EmailChange{NewEmail: "new@example.test", Password: "old password"})
		},
		"delete": func(s *accounts.Service, who session.Identity) error {
			return s.Delete(t.Context(), who, "old password")
		},
	}
	meanwhile := map[string]func(w *world, who session.Identity){
		"disabled": func(w *world, who session.Identity) {
			c := *w.users[who.UserID]
			c.Disable(user.Disabling{})
			w.users[who.UserID] = &c
		},
		"signed out":    func(w *world, who session.Identity) { w.open[who.SessionID].End(now, session.Logout) },
		"session swept": func(w *world, who session.Identity) { delete(w.open, who.SessionID) },
	}
	for change, run := range changes {
		for event, happen := range meanwhile {
			w := newWorld(t)
			_, who := w.signedIn()
			w.onHash = func() {
				w.onHash = nil
				happen(w, who)
			}
			if err := run(w.service(), who); !errors.Is(err, session.ErrInvalidAccessToken) {
				t.Errorf("%s while %s: got %v", change, event, err)
			}
			u := w.users[who.UserID]
			if u == nil || u.PasswordHash() != "hashed:old password" || len(w.tokens) != 0 || len(w.mail) != 0 {
				t.Errorf("%s while %s: something changed", change, event)
			}
		}
	}
	w := newWorld(t)
	_, who := w.signedIn()
	w.fail["sessions.get"] = errors.New("broken")
	if err := w.service().Delete(t.Context(), who, "old password"); !errors.Is(err, w.fail["sessions.get"]) || len(w.users) != 1 {
		t.Fatalf("got %v", err)
	}
}

func TestLinksOfAccountsThatMayNotBeUsed(t *testing.T) {
	w := newWorld(t)
	ada, _ := w.signedIn()
	tok, plain := user.IssueEmailChangeToken(ada.ID(), user.RestoreEmail("new@example.test"), now)
	if err := (tokens{w}).Replace(t.Context(), tok); err != nil {
		t.Fatal(err)
	}
	ada.Disable(user.Disabling{})
	if err := w.service().ConfirmEmailChange(t.Context(), mailed(w, plain, "old password")); !errors.Is(err, user.ErrInvalidLinkToken) || w.ada() == nil {
		t.Fatalf("a disabled account moved: %v", err)
	}
	// An account deleted after its link was looked up is just a bad link.
	ada.Enable()
	w.fail["users.lock"] = user.ErrNotFound
	if err := w.service().ConfirmEmailChange(t.Context(), mailed(w, plain, "old password")); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatalf("got %v", err)
	}
}

// Each change to an account is recorded with it, and a change whose record
// fails does not happen.
func TestAccountHistory(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	ctx := activity.WithClient(t.Context(), activity.Client{IP: "203.0.113.7", UserAgent: "test"})
	if err := s.Register(ctx, accounts.Registration{AppID: w.app.ID(), Email: "ada@example.test", Password: "old password, long"}); err != nil {
		t.Fatal(err)
	}
	if err := s.VerifyEmail(ctx, verification(w.app.ID(), tokenOf(t, w.mail[0].Link), "old password, long")); err != nil {
		t.Fatal(err)
	}
	if err := s.RequestPasswordReset(ctx, w.app.ID(), "ada@example.test"); err != nil {
		t.Fatal(err)
	}
	if err := s.ResetPassword(ctx, accounts.PasswordReset{
		AppID: w.app.ID(), Token: tokenOf(t, w.mail[1].Link), Password: "another long password",
	}); err != nil {
		t.Fatal(err)
	}
	ada := w.ada()
	who := session.Identity{AppID: w.app.ID(), UserID: ada.ID(), SessionID: uuid.NewV7()}
	w.open[who.SessionID] = session.Restore(who.SessionID, who.AppID, who.UserID, now, now.Add(time.Hour), nil, [sha256.Size]byte{}, now.Add(time.Hour))
	if err := s.Delete(ctx, who, "wrong"); !errors.Is(err, user.ErrWrongPassword) {
		t.Fatal(err)
	}
	if err := s.ChangePassword(ctx, who, accounts.PasswordChange{Current: "another long password", New: "a third long password"}); err != nil {
		t.Fatal(err)
	}
	if err := s.ChangeEmail(ctx, who, accounts.EmailChange{NewEmail: "new@example.test", Password: "a third long password"}); err != nil {
		t.Fatal(err)
	}
	link := w.mail[len(w.mail)-2].Link
	if err := s.ConfirmEmailChange(ctx, mailed(w, tokenOf(t, link), "a third long password")); err != nil {
		t.Fatal(err)
	}
	o := w.operator()
	if _, err := o.Disable(ctx, w.app.ID(), ada.ID(), user.Disabling{}); err != nil {
		t.Fatal(err)
	}
	if _, err := o.Enable(ctx, w.app.ID(), ada.ID()); err != nil {
		t.Fatal(err)
	}
	want := []activity.Kind{
		activity.Registered, activity.EmailVerified, activity.PasswordReset, activity.PasswordRejected,
		activity.PasswordChanged, activity.EmailChangeRequested, activity.EmailChanged, activity.Disabled, activity.Enabled,
	}
	if !slices.Equal(w.happened(), want) {
		t.Fatalf("recorded %v, want %v", w.happened(), want)
	}
	// The user reads these, so the operator's own carry nothing of the
	// operator's request.
	client := activity.ClientFrom(ctx)
	for _, e := range w.events {
		want := client
		if e.Kind == activity.Disabled || e.Kind == activity.Enabled {
			want = activity.Client{}
		}
		if e.UserID != ada.ID() || e.Client != want || !e.At.Equal(now) {
			t.Fatalf("event %+v", e)
		}
	}

	newest, next, err := s.History(t.Context(), who, uuid.UUID{}, 2)
	if err != nil || len(newest) != 2 || newest[0].Kind != activity.Enabled || next != newest[1].ID {
		t.Fatalf("history: %v", err)
	}
	if all, _, err := o.History(t.Context(), w.app.ID(), ada.ID(), uuid.UUID{}, 0); err != nil || len(all) != len(want) {
		t.Fatalf("the operator's view: %v", err)
	}
	if _, _, err := o.History(t.Context(), w.other.ID(), ada.ID(), uuid.UUID{}, 0); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("another app's user: %v", err)
	}

	w.fail["events"] = errors.New("broken")
	if _, err := o.Disable(t.Context(), w.app.ID(), ada.ID(), user.Disabling{}); err == nil || !w.users[ada.ID()].CanSignIn() {
		t.Fatalf("an unrecorded disable stuck: %v", err)
	}
	if err := s.ChangePassword(t.Context(), who, accounts.PasswordChange{Current: "wrong", New: "a fourth long password"}); !errors.Is(err, w.fail["events"]) {
		t.Fatalf("an unrecorded rejection: %v", err)
	}
	if err := s.ChangePassword(t.Context(), who, accounts.PasswordChange{Current: "a third long password", New: "a fourth long password"}); err == nil ||
		w.users[ada.ID()].PasswordHash() != "hashed:a third long password" {
		t.Fatalf("an unrecorded change stuck: %v", err)
	}
	if err := s.Register(t.Context(), accounts.Registration{AppID: w.app.ID(), Email: "bo@example.test", Password: "a long enough password"}); err == nil {
		t.Fatal("an unrecorded sign-up stuck")
	}
}
