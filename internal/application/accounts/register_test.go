package accounts_test

import (
	"errors"
	"testing"

	"github.com/luminyra/seal"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/admission"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
)

func register(w *world) *accounts.Service { return w.service() }

func TestRegister(t *testing.T) {
	w := newWorld(t)
	cmd := accounts.Registration{AppID: w.app.ID(), Email: " ada@example.test ", Password: "correct horse battery", DisplayName: "Ada"}
	if err := register(w).Register(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	if len(w.users) != 1 || w.hashes != 1 {
		t.Fatal("the user was not hashed and stored exactly once")
	}
	var u *user.User
	for _, u = range w.users {
	}
	if u.PoolID() != w.app.PoolID() || u.Email().String() != "ada@example.test" || u.PasswordHash() != "hashed:correct horse battery" ||
		!u.CreatedAt().Equal(now) || u.EmailVerified() {
		t.Fatal("the stored user does not match the command")
	}
	plain := w.lastLinkToken(accounts.VerifyEmailMail)
	if tok, ok := w.tokens[seal.HashOpaqueToken(plain)]; !ok || tok.UserID() != u.ID() || tok.Purpose() != user.VerifyEmail {
		t.Fatal("the mailed link does not carry the stored token")
	}

	// A second sign-up with the address does the same work, creates
	// nothing, and warns the owner.
	cmd.Email = "ADA@example.test"
	if err := register(w).Register(t.Context(), cmd); err != nil {
		t.Fatal(err)
	}
	if len(w.users) != 1 || w.hashes != 2 || len(w.tokens) != 1 {
		t.Fatal("a duplicate sign-up changed the store or skipped hashing")
	}
	if m := w.mail[len(w.mail)-1]; m.Template != accounts.AccountExistsMail || m.To != "ADA@example.test" || m.Link != "" {
		t.Fatalf("got %+v, want an account-exists notice", m)
	}
}

func TestRegisterWithoutVerifyPage(t *testing.T) {
	w := newWorld(t)
	w.app = app.Restore(w.app.ID(), "Shop", nil, app.EmailLinks{}, now)
	if err := register(w).Register(t.Context(), accounts.Registration{
		AppID: w.app.ID(), Email: "ada@example.test", Password: "correct horse battery",
	}); err != nil {
		t.Fatal(err)
	}
	if len(w.users) != 1 || len(w.tokens) != 0 || len(w.mail) != 0 {
		t.Fatal("a token was mailed to a page the app does not have")
	}
}

func TestRegisterReportsEveryInvalidField(t *testing.T) {
	w := newWorld(t)
	err := register(w).Register(t.Context(), accounts.Registration{AppID: w.app.ID(), Email: "nope", Password: "short"})
	if ve, ok := errors.AsType[*veto.Error](err); !ok || len(ve.Violations) != 2 {
		t.Fatalf("got %v, want violations for email and password", err)
	}
	if w.hashes != 0 || len(w.users) != 0 {
		t.Fatal("an invalid command reached the hasher or the store")
	}
}

func TestRegisterFailures(t *testing.T) {
	for name, tc := range map[string]struct {
		fail        string
		displayName string
	}{
		"hasher":       {fail: "hash"},
		"app lookup":   {fail: "apps.get"},
		"store":        {fail: "users.add"},
		"mail":         {fail: "mail"},
		"display name": {displayName: "\x00"},
	} {
		t.Run(name, func(t *testing.T) {
			w := newWorld(t)
			boom := errors.New(name + " down")
			if tc.fail != "" {
				w.fail[tc.fail] = boom
			}
			err := register(w).Register(t.Context(), accounts.Registration{
				AppID: w.app.ID(), Email: "ada@example.test", Password: "correct horse battery", DisplayName: tc.displayName,
			})
			if err == nil || (tc.fail != "" && !errors.Is(err, boom)) {
				t.Fatalf("got %v", err)
			}
			if len(w.users) != 0 || len(w.mail) != 0 {
				t.Fatal("a failed sign-up left a user or mail behind")
			}
		})
	}
}

func TestRegistrationAdmission(t *testing.T) {
	for policy, want := range map[string]error{app.Closed: admission.ErrClosed, app.InviteOnly: admission.ErrRequired} {
		w := newWorld(t)
		if err := w.app.SetAdmission(policy); err != nil {
			t.Fatal(err)
		}
		err := register(w).Register(t.Context(), accounts.Registration{AppID: w.app.ID(), Email: "ada@example.test", Password: "correct horse battery"})
		if !errors.Is(err, want) || len(w.users)+len(w.mail)+len(w.tokens) != 0 {
			t.Fatalf("%s: %v, %d users", policy, err, len(w.users))
		}
	}
}
