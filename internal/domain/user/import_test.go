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
	u, err := user.Import(uuid.NewV7(), uuid.NewV7(), email, " Ada ", "", false, now)
	if err != nil || u.DisplayName() != "Ada" || u.PasswordHash() != "" || u.EmailVerified() || !u.CanSignIn() || !u.CreatedAt().Equal(now) {
		t.Fatalf("got %+v, %v", u, err)
	}
	u, err = user.Import(uuid.NewV7(), uuid.NewV7(), email, "", "hash", true, now)
	if err != nil || u.PasswordHash() != "hash" || !u.EmailVerified() {
		t.Fatalf("got %+v, %v", u, err)
	}
	if _, err := user.Import(uuid.NewV7(), uuid.NewV7(), email, strings.Repeat("a", 101), "", false, now); err == nil {
		t.Fatal("a name too long was accepted")
	}
}
