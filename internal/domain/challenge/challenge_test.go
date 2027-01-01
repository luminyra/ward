package challenge_test

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestPolicyOfACode(t *testing.T) {
	now := time.Now()
	policy := challenge.Policy{Lifetime: 2 * time.Minute, MaxAttempts: 3}
	email, err := user.ParseEmail("ada@example.test")
	if err != nil {
		t.Fatal(err)
	}
	c, code := challenge.New(uuid.NewV7(), uuid.NewV7(), uuid.UUID{}, challenge.SignIn, email.Identifier(), now, policy)
	if !c.ExpiresAt().Equal(now.Add(2 * time.Minute)) {
		t.Fatalf("expires at %s", c.ExpiresAt())
	}
	if err := c.Try(code, now.Add(2*time.Minute), policy); !errors.Is(err, challenge.ErrInvalidCode) || c.Attempts() != 0 {
		t.Fatalf("after its lifetime: %v, %d attempts", err, c.Attempts())
	}
	for range 3 {
		if err := c.Try("wrong", now, policy); !errors.Is(err, challenge.ErrInvalidCode) {
			t.Fatal(err)
		}
	}
	if err := c.Try(code, now, policy); !errors.Is(err, challenge.ErrInvalidCode) {
		t.Fatalf("after three wrong tries: %v", err)
	}
	// What bounds the tries is the policy of the moment.
	if err := c.Try(code, now, challenge.Policy{MaxAttempts: 4}); err != nil {
		t.Fatal(err)
	}
}
