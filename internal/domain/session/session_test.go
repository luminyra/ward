package session

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/pkg/token"
)

var (
	t0     = time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	policy = Policy{Idle: 24 * time.Hour, Lifetime: 72 * time.Hour}
)

func TestStart(t *testing.T) {
	appID, userID := uuid.NewV7(), uuid.NewV7()
	s, plain := Start(uuid.NewV7(), appID, userID, t0, policy)
	if s.AppID() != appID || s.UserID() != userID || !s.CreatedAt().Equal(t0) || s.EndedAt() != nil {
		t.Fatal("Start did not keep its inputs")
	}
	if s.Token() != token.Hash(plain) || !s.TokenExpiresAt().Equal(t0.Add(policy.Idle)) || !s.ExpiresAt().Equal(t0.Add(policy.Lifetime)) {
		t.Fatal("Start set the wrong token or expiry")
	}
	r := Restore(s.ID(), appID, userID, s.CreatedAt(), s.ExpiresAt(), nil, s.Token(), s.TokenExpiresAt())
	if *r != *s {
		t.Fatal("Restore did not keep its inputs")
	}
}

func TestRefresh(t *testing.T) {
	appID := uuid.NewV7()
	s, first := Start(uuid.NewV7(), appID, uuid.NewV7(), t0, policy)
	second, err := s.Refresh(appID, token.Hash(first), t0.Add(time.Hour), policy)
	if err != nil || s.Token() != token.Hash(second) || !s.TokenExpiresAt().Equal(t0.Add(25*time.Hour)) {
		t.Fatalf("refresh: %v", err)
	}
	if _, err := s.Refresh(uuid.NewV7(), token.Hash(second), t0.Add(time.Hour), policy); !errors.Is(err, ErrInvalidToken) || s.EndedAt() != nil {
		t.Fatal("another app refreshed the session, or ended it")
	}
	third, err := s.Refresh(appID, token.Hash(second), t0.Add(24*time.Hour), policy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Refresh(appID, token.Hash(third), t0.Add(48*time.Hour), policy); !errors.Is(err, ErrInvalidToken) {
		t.Fatal("an expired token was refreshed")
	}
	// Reusing a replaced token ends the session for good.
	if _, err := s.Refresh(appID, token.Hash(first), t0.Add(49*time.Hour), policy); !errors.Is(err, ErrInvalidToken) {
		t.Fatal("a reused token was accepted")
	}
	if s.EndedAt() == nil || !s.EndedAt().Equal(t0.Add(49*time.Hour)) {
		t.Fatal("reuse did not end the session")
	}
	if _, err := s.Refresh(appID, token.Hash(third), t0.Add(49*time.Hour), policy); !errors.Is(err, ErrInvalidToken) {
		t.Fatal("an ended session was refreshed")
	}
	s.End(t0.Add(70 * time.Hour))
	if !s.EndedAt().Equal(t0.Add(49 * time.Hour)) {
		t.Fatal("End moved the end time")
	}
}

// A refresh token never outlives its session.
func TestTokenExpiryIsCapped(t *testing.T) {
	s, _ := Start(uuid.NewV7(), uuid.NewV7(), uuid.NewV7(), t0, Policy{Idle: 24 * time.Hour, Lifetime: 2 * time.Hour})
	if !s.TokenExpiresAt().Equal(s.ExpiresAt()) {
		t.Fatalf("the token expires at %v, after the session", s.TokenExpiresAt())
	}
}
