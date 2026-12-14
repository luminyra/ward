package command_test

import (
	"context"
	"errors"
	"testing"
	"testing/synctest"
	"time"

	"github.com/luminyra/ward/internal/application/user/command"
	"github.com/luminyra/ward/internal/domain/user"
)

// Known and unknown addresses answer after the same time, so that timing
// does not tell which are registered.
func TestMailRequestsTakeAsLongForUnknownAddresses(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		w := newWorld(t)
		w.register("ada@example.test", user.Active, false)
		request := command.NewRequestPasswordResetHandler(users{w}, w.mailing())
		resend := command.NewResendVerificationEmailHandler(users{w}, w.mailing())
		for _, address := range []string{"ada@example.test", "nobody@example.test"} {
			for name, call := range map[string]func() error{
				"reset": func() error {
					return request.Handle(t.Context(), command.RequestPasswordResetCommand{AppID: w.app.ID(), Email: address})
				},
				"resend": func() error {
					return resend.Handle(t.Context(), command.ResendVerificationEmailCommand{AppID: w.app.ID(), Email: address})
				},
			} {
				start := time.Now()
				if err := call(); err != nil {
					t.Fatal(err)
				}
				if took := time.Since(start); took != 250*time.Millisecond {
					t.Errorf("%s for %s took %v", name, address, took)
				}
			}
		}
		if len(w.mail) != 2 {
			t.Fatalf("got %d mails, want one reset and one verification", len(w.mail))
		}

		// A caller who gives up does not wait out the floor.
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond)
		defer cancel()
		err := request.Handle(ctx, command.RequestPasswordResetCommand{AppID: w.app.ID(), Email: "nobody@example.test"})
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("got %v, want the deadline", err)
		}
	})
}
