package user

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/pkg/token"
)

func TestLinkToken(t *testing.T) {
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	userID := uuid.NewV7()
	verify, plain := IssueLinkToken(userID, VerifyEmail, now)
	if verify.Digest() != token.Hash(plain) || verify.UserID() != userID || verify.Purpose() != VerifyEmail {
		t.Fatal("IssueLinkToken did not keep its inputs")
	}
	if !verify.ExpiresAt().Equal(now.Add(24 * time.Hour)) {
		t.Fatalf("a verification token expires at %v", verify.ExpiresAt())
	}
	reset, _ := IssueLinkToken(userID, ResetPassword, now)
	if !reset.ExpiresAt().Equal(now.Add(time.Hour)) {
		t.Fatalf("a reset token expires at %v", reset.ExpiresAt())
	}
	if err := reset.Redeem(now.Add(time.Hour - time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := reset.Redeem(now.Add(time.Hour)); !errors.Is(err, ErrInvalidLinkToken) {
		t.Fatal("an expired token was redeemed")
	}
	restored := RestoreLinkToken(reset.Digest(), userID, ResetPassword, reset.ExpiresAt(), Email{})
	if *restored != *reset {
		t.Fatal("RestoreLinkToken did not keep its inputs")
	}
}
