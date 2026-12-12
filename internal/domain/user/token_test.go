package user

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/pkg/token"
)

func TestToken(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	userID := uuid.NewV7()
	verify, plain := IssueToken(userID, VerifyEmail, now)
	if verify.Digest() != token.Hash(plain) || verify.UserID() != userID || verify.Purpose() != VerifyEmail {
		t.Fatal("IssueToken did not keep its inputs")
	}
	if !verify.ExpiresAt().Equal(now.Add(24 * time.Hour)) {
		t.Fatalf("a verification token expires at %v", verify.ExpiresAt())
	}
	reset, _ := IssueToken(userID, ResetPassword, now)
	if !reset.ExpiresAt().Equal(now.Add(time.Hour)) {
		t.Fatalf("a reset token expires at %v", reset.ExpiresAt())
	}
	if err := reset.Redeem(now.Add(time.Hour - time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := reset.Redeem(now.Add(time.Hour)); !errors.Is(err, ErrInvalidToken) {
		t.Fatal("an expired token was redeemed")
	}
	restored := RestoreToken(reset.Digest(), userID, ResetPassword, reset.ExpiresAt())
	if *restored != *reset {
		t.Fatal("RestoreToken did not keep its inputs")
	}
}
