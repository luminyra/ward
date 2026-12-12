package command_test

import (
	"errors"
	"slices"
	"testing"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/user/command"
	"github.com/luminyra/ward/internal/application/user/port"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestPasswordReset(t *testing.T) {
	w := newWorld(t)
	u := w.register("ada@example.test", user.Active, false)
	request := command.NewRequestPasswordResetHandler(users{w}, w.mailing())
	if _, err := request.Handle(t.Context(), command.RequestPasswordResetCommand{AppID: w.app.ID(), Email: "ada@example.test"}); err != nil {
		t.Fatal(err)
	}
	plain := w.lastLinkToken("ada@example.test", port.ResetPasswordMail)
	if m := w.mail[len(w.mail)-1]; m.Link[:len("https://shop.example.com/reset?lang=en&token=")] != "https://shop.example.com/reset?lang=en&token=" {
		t.Fatalf("the link %q lost the page's own query", m.Link)
	}

	reset := command.NewResetPasswordHandler(users{w}, hasher{w}, sessions{w}, w.mailing())
	// A weak password fails and leaves the token usable.
	_, err := reset.Handle(t.Context(), command.ResetPasswordCommand{AppID: w.app.ID(), Token: plain, Password: "ada@example.test"})
	var ve *veto.Error
	if !errors.As(err, &ve) {
		t.Fatalf("got %v, want a validation error", err)
	}
	sent := len(w.mail)
	if _, err := reset.Handle(t.Context(), command.ResetPasswordCommand{AppID: w.app.ID(), Token: plain, Password: "a brand new password"}); err != nil {
		t.Fatal(err)
	}
	got := w.users[u.ID()]
	if got.PasswordHash() != "hashed:a brand new password" || !got.EmailVerified() {
		t.Fatal("the reset did not change the password and verify the address")
	}
	if !slices.Equal(w.ended, []uuid.UUID{u.ID()}) {
		t.Fatal("the user's sessions did not end")
	}
	if len(w.mail) != sent+1 || w.mail[sent].Template != port.PasswordChangedMail || w.mail[sent].Link != "" {
		t.Fatal("no password-changed notice was sent")
	}
	if _, err := reset.Handle(t.Context(), command.ResetPasswordCommand{AppID: w.app.ID(), Token: plain, Password: "another new password"}); !errors.Is(err, user.ErrInvalidToken) {
		t.Fatal("a reset token worked twice")
	}

	// Disabled and unknown accounts get no link.
	w.register("off@example.test", user.Disabled, true)
	sent = len(w.mail)
	for _, address := range []string{"off@example.test", "nobody@example.test"} {
		if _, err := request.Handle(t.Context(), command.RequestPasswordResetCommand{AppID: w.app.ID(), Email: address}); err != nil {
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
			if _, err := command.NewRequestPasswordResetHandler(users{w}, w.mailing()).Handle(t.Context(),
				command.RequestPasswordResetCommand{AppID: w.app.ID(), Email: "ada@example.test"}); err != nil {
				t.Fatal(err)
			}
			plain := w.lastLinkToken("ada@example.test", port.ResetPasswordMail)
			boom := errors.New(fail + " down")
			w.fail[fail] = boom
			_, err := command.NewResetPasswordHandler(users{w}, hasher{w}, sessions{w}, w.mailing()).Handle(t.Context(),
				command.ResetPasswordCommand{AppID: w.app.ID(), Token: plain, Password: "a brand new password"})
			if !errors.Is(err, boom) {
				t.Fatalf("got %v", err)
			}
			if w.users[u.ID()].PasswordHash() != "hashed:old password" || len(w.tokens) != 1 {
				t.Fatal("a failed reset changed the password or used up the token")
			}
		})
	}
}
