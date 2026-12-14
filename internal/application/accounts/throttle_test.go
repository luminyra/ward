package accounts_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/luminyra/ward/internal/application/accounts"
)

// Only a request that reaches an account counts against it, and a refused
// one does nothing.
func TestAccountThrottle(t *testing.T) {
	w := newWorld(t)
	s, ctx, id := w.service(), t.Context(), w.app.ID()
	const address, password = "ada@example.test", "correct horse battery"

	// Refused on sight: nothing is asked of the throttle.
	for _, err := range []error{
		s.Register(ctx, accounts.Registration{AppID: id, Email: "nope", Password: password}),
		s.Register(ctx, accounts.Registration{AppID: id, Email: address, Password: "short"}),
		s.Register(ctx, accounts.Registration{AppID: id, Email: address, Password: "ADA@example.test"}),
		s.RequestPasswordReset(ctx, id, "nope"),
		s.ResendVerificationEmail(ctx, id, ""),
	} {
		if err == nil {
			t.Fatal("an invalid request was accepted")
		}
	}
	if len(w.throttled) != 0 {
		t.Fatalf("invalid requests counted against %q", w.throttled)
	}

	refused := errors.New("too many")
	w.fail["throttle"] = refused
	for _, err := range []error{
		s.Register(ctx, accounts.Registration{AppID: id, Email: address, Password: password}),
		s.RequestPasswordReset(ctx, id, address),
		s.ResendVerificationEmail(ctx, id, address),
	} {
		if !errors.Is(err, refused) {
			t.Fatalf("got %v, want the throttle's refusal", err)
		}
	}
	if !slices.Equal(w.throttled, []string{address, address, address}) || w.hashes != 0 || len(w.users) != 0 || len(w.mail) != 0 {
		t.Fatalf("throttled %q with %d hashes", w.throttled, w.hashes)
	}
}
