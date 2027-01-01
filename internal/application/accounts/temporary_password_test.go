package accounts_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// The user replaces a temporary password with another one. The token came
// with no mail, so the address stays unverified.
func TestReplaceTemporaryPassword(t *testing.T) {
	w := newWorld(t)
	u := w.register("ada@example.test", user.Active, false)
	if _, err := w.operator().SetTemporaryPassword(t.Context(), w.app.ID(), u.ID(), "a given password"); err != nil {
		t.Fatal(err)
	}
	if !w.users[u.ID()].PasswordTemporary() {
		t.Fatal("the password is not temporary")
	}
	token, plain := user.IssueLinkToken(u.ID(), user.ResetPassword, now)
	w.tokens[token.Digest()] = token
	reset := accounts.PasswordReset{AppID: w.app.ID(), Token: plain, Password: "a given password"}
	if err := w.service().ResetPassword(t.Context(), reset); err == nil || !strings.Contains(err.Error(), "temporary") {
		t.Fatalf("the same password: %v", err)
	}
	reset.Password = "a password of my own"
	if err := w.service().ResetPassword(t.Context(), reset); err != nil {
		t.Fatal(err)
	}
	if got := w.users[u.ID()]; got.PasswordTemporary() || got.EmailVerified() || got.PasswordHash() != "hashed:a password of my own" {
		t.Fatalf("after: temporary %v, verified %v", got.PasswordTemporary(), got.EmailVerified())
	}
}

type lastAdmin uuid.UUID

func (l lastAdmin) Keep(_ context.Context, userID uuid.UUID) error {
	if userID == uuid.UUID(l) {
		return user.ErrLastAdmin
	}
	return nil
}

func TestLastAdministratorStays(t *testing.T) {
	w := newWorld(t)
	root, ada := w.register("root@example.test", user.Active, true), w.register("ada@example.test", user.Active, true)
	o, s := w.operator(), w.service()
	o.Admins, s.Admins = lastAdmin(root.ID()), lastAdmin(root.ID())
	ctx := t.Context()
	if _, err := o.Disable(ctx, w.app.ID(), root.ID(), user.Disabling{}); !errors.Is(err, user.ErrLastAdmin) {
		t.Errorf("disable: %v", err)
	}
	if err := o.Delete(ctx, w.app.ID(), root.ID()); !errors.Is(err, user.ErrLastAdmin) {
		t.Errorf("delete: %v", err)
	}
	who := session.Identity{AppID: w.app.ID(), UserID: root.ID()}
	if err := s.Delete(ctx, who, "old password"); !errors.Is(err, user.ErrLastAdmin) {
		t.Errorf("delete their own: %v", err)
	}
	if _, err := o.Disable(ctx, w.app.ID(), ada.ID(), user.Disabling{}); err != nil {
		t.Errorf("disable another: %v", err)
	}
	if err := o.Delete(ctx, w.app.ID(), ada.ID()); err != nil {
		t.Errorf("delete another: %v", err)
	}
}
