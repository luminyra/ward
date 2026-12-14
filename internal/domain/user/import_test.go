package user_test

import (
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/user"
)

func TestImport(t *testing.T) {
	email, err := user.ParseEmail("ada@example.test")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	claims := []user.Claim{{Identifier: email.Identifier()}}
	u, err := user.Import(uuid.NewV7(), uuid.NewV7(), claims, " Ada ", "", now)
	if err != nil || u.DisplayName() != "Ada" || u.PasswordHash() != "" || u.EmailVerified() || !u.CanSignIn() || !u.CreatedAt().Equal(now) {
		t.Fatalf("got %+v, %v", u, err)
	}
	verified := []user.Claim{{Identifier: email.Identifier(), VerifiedAt: &now}}
	u, err = user.Import(uuid.NewV7(), uuid.NewV7(), verified, "", "hash", now)
	if err != nil || u.PasswordHash() != "hash" || !u.EmailVerified() {
		t.Fatalf("got %+v, %v", u, err)
	}
	if _, err := user.Import(uuid.NewV7(), uuid.NewV7(), claims, strings.Repeat("a", 101), "", now); err == nil {
		t.Fatal("a name too long was accepted")
	}
}
