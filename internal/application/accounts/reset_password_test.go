package accounts_test

import (
	"errors"
	"slices"
	"testing"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestPasswordReset(t *testing.T) {
	w := newWorld(t)
	u := w.register("ada@example.test", user.Active, false)
	request := w.service()
	if err := request.RequestPasswordReset(t.Context(), w.app.ID(), "ada@example.test"); err != nil {
		t.Fatal(err)
	}
	plain := w.lastLinkToken(accounts.ResetPasswordMail)
	if m := w.mail[len(w.mail)-1]; m.Link[:len("https://shop.example.com/reset?lang=en&token=")] != "https://shop.example.com/reset?lang=en&token=" {
		t.Fatalf("the link %q lost the page's own query", m.Link)
	}

	reset := w.service()
	// A weak password fails and leaves the token usable.
	err := reset.ResetPassword(t.Context(), accounts.PasswordReset{AppID: w.app.ID(), Token: plain, Password: "ada@example.test"})
	if _, ok := errors.AsType[*veto.Error](err); !ok {
		t.Fatalf("got %v, want a validation error", err)
	}
	sent := len(w.mail)
	if err := reset.ResetPassword(t.Context(), accounts.PasswordReset{AppID: w.app.ID(), Token: plain, Password: "a brand new password"}); err != nil {
		t.Fatal(err)
	}
	got := w.users[u.ID()]
	if got.PasswordHash() != "hashed:a brand new password" || !got.EmailVerified() {
		t.Fatal("the reset did not change the password and verify the address")
	}
	if w.hashedInTx {
		t.Fatal("the password was hashed inside the transaction")
	}
	if !slices.Equal(w.ended, []uuid.UUID{u.ID()}) || w.reason != session.PasswordReset {
		t.Fatal("the user's sessions did not end for the reset")
	}
	if len(w.mail) != sent+1 || w.mail[sent].Template != accounts.PasswordChangedMail || w.mail[sent].Link != "" {
		t.Fatal("no password-changed notice was sent")
	}
	if err := reset.ResetPassword(t.Context(), accounts.PasswordReset{AppID: w.app.ID(), Token: plain, Password: "another new password"}); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatal("a reset token worked twice")
	}

	// Disabled and unknown accounts get no link.
	w.register("off@example.test", user.Disabled, true)
	sent = len(w.mail)
	for _, address := range []string{"off@example.test", "nobody@example.test"} {
		if err := request.RequestPasswordReset(t.Context(), w.app.ID(), address); err != nil {
			t.Fatal(err)
		}
	}
	if len(w.mail) != sent {
		t.Fatal("a reset link went to an account that cannot sign in")
	}
}

func TestResetPasswordFailuresRollBack(t *testing.T) {
	for _, fail := range []string{"hash", "sessions", "apps.get", "mail"} {
		t.Run(fail, func(t *testing.T) {
			w := newWorld(t)
			u := w.register("ada@example.test", user.Active, false)
			if err := w.service().RequestPasswordReset(t.Context(), w.app.ID(), "ada@example.test"); err != nil {
				t.Fatal(err)
			}
			plain := w.lastLinkToken(accounts.ResetPasswordMail)
			boom := errors.New(fail + " down")
			w.fail[fail] = boom
			err := w.service().ResetPassword(t.Context(), accounts.PasswordReset{AppID: w.app.ID(), Token: plain, Password: "a brand new password"})
			if !errors.Is(err, boom) {
				t.Fatalf("got %v", err)
			}
			if w.users[u.ID()].PasswordHash() != "hashed:old password" || len(w.tokens) != 1 {
				t.Fatal("a failed reset changed the password or used up the token")
			}
		})
	}
}

// A token used up while the password is hashed fails the reset.
func TestResetPasswordLosesARace(t *testing.T) {
	w := newWorld(t)
	u := w.register("ada@example.test", user.Active, false)
	if err := w.service().RequestPasswordReset(t.Context(), w.app.ID(), "ada@example.test"); err != nil {
		t.Fatal(err)
	}
	plain := w.lastLinkToken(accounts.ResetPasswordMail)
	w.onHash = func() { clear(w.tokens) }
	err := w.service().ResetPassword(t.Context(), accounts.PasswordReset{AppID: w.app.ID(), Token: plain, Password: "a brand new password"})
	if !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatalf("got %v, want ErrInvalidLinkToken", err)
	}
	if w.users[u.ID()].PasswordHash() != "hashed:old password" || len(w.ended) != 0 {
		t.Fatal("a reset with a used token changed the account")
	}
}
