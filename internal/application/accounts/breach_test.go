package accounts_test

import (
	"errors"
	"testing"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/user"
)

// An exposed password cannot be set by signing up, resetting or changing.
func TestExposedPasswordsAreRefused(t *testing.T) {
	refused := func(t *testing.T, w *world, field string, err error) {
		t.Helper()
		if ve, ok := errors.AsType[*veto.Error](err); !ok || len(ve.Violations) != 1 || ve.Violations[0].Field != field || ve.Violations[0].Reason != "BREACHED" {
			t.Fatalf("got %v", err)
		}
		if w.hashes != 0 || len(w.ended) != 0 || len(w.throttled) != 0 || len(w.guessed) != 0 {
			t.Fatal("something happened all the same")
		}
	}

	w := newWorld(t)
	refused(t, w, "password", w.service().Register(t.Context(), accounts.Registration{AppID: w.app.ID(), Email: "new@example.test", Password: exposedPassword}))
	if len(w.users) != 0 {
		t.Fatal("the user was stored")
	}

	_, who := w.signedIn()
	refused(t, w, "new_password", w.service().ChangePassword(t.Context(), who, accounts.PasswordChange{Current: "old password", New: exposedPassword}))

	plain := w.issue(t, user.ResetPassword)
	refused(t, w, "password", w.service().ResetPassword(t.Context(), accounts.PasswordReset{AppID: w.app.ID(), Token: plain, Password: exposedPassword}))
	if len(w.tokens) != 1 {
		t.Fatal("the reset link was used up")
	}
}

// A pool may take passwords that breaches have exposed.
func TestBreachedPasswordsAllowed(t *testing.T) {
	w := newWorld(t)
	if err := w.app.SetPasswordPolicy(user.PasswordPolicy{AllowBreached: true}); err != nil {
		t.Fatal(err)
	}
	if err := w.service().Register(t.Context(), accounts.Registration{AppID: w.app.ID(), Email: "new@example.test", Password: exposedPassword}); err != nil {
		t.Fatal(err)
	}
	rules, err := w.service().Rules(t.Context(), w.app.ID())
	if err != nil || rules.Passwords.MinLength != user.DefaultPasswordLength || len(rules.SignUp) == 0 {
		t.Fatalf("rules %+v, %v", rules, err)
	}
}
