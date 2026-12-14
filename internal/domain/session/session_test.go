package session

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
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
	if s.Token() != seal.HashOpaqueToken(plain) || !s.TokenExpiresAt().Equal(t0.Add(policy.Idle)) || !s.ExpiresAt().Equal(t0.Add(policy.Lifetime)) {
		t.Fatal("Start set the wrong token or expiry")
	}
	r := Restore(s.ID(), appID, userID, s.CreatedAt(), s.ExpiresAt(), nil, s.Token(), s.TokenExpiresAt())
	if *r != *s {
		t.Fatal("Restore did not keep its inputs")
	}
}

// current and replaced describe a presented token as the repository
// finds it.
func current(plain string) Presented { return Presented{Digest: seal.HashOpaqueToken(plain)} }

func replaced(plain string, at time.Time) Presented {
	return Presented{Digest: seal.HashOpaqueToken(plain), ReplacedAt: &at}
}

func TestRefresh(t *testing.T) {
	appID := uuid.NewV7()
	s, first := Start(uuid.NewV7(), appID, uuid.NewV7(), t0, policy)
	second, err := s.Refresh(appID, current(first), t0.Add(time.Hour), policy)
	if err != nil || s.Token() != seal.HashOpaqueToken(second) || !s.TokenExpiresAt().Equal(t0.Add(25*time.Hour)) {
		t.Fatalf("refresh: %v", err)
	}
	if _, err := s.Refresh(uuid.NewV7(), current(second), t0.Add(time.Hour), policy); !errors.Is(err, ErrInvalidToken) || s.EndedAt() != nil {
		t.Fatal("another app refreshed the session, or ended it")
	}
	third, err := s.Refresh(appID, current(second), t0.Add(24*time.Hour), policy)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Refresh(appID, current(third), t0.Add(48*time.Hour), policy); !errors.Is(err, ErrInvalidToken) {
		t.Fatal("an expired token was refreshed")
	}
	// Reusing a replaced token ends the session for good.
	if _, err := s.Refresh(appID, replaced(first, t0.Add(time.Hour)), t0.Add(49*time.Hour), policy); !errors.Is(err, ErrInvalidToken) {
		t.Fatal("a reused token was accepted")
	}
	if s.EndedAt() == nil || !s.EndedAt().Equal(t0.Add(49*time.Hour)) {
		t.Fatal("reuse did not end the session")
	}
	if _, err := s.Refresh(appID, current(third), t0.Add(49*time.Hour), policy); !errors.Is(err, ErrInvalidToken) {
		t.Fatal("an ended session was refreshed")
	}
	s.End(t0.Add(70*time.Hour), Revoked)
	if !s.EndedAt().Equal(t0.Add(49*time.Hour)) || s.EndReason() != TokenReused {
		t.Fatal("End moved the end time or reason")
	}
}

// A refresh token never outlives its session.
func TestTokenExpiryIsCapped(t *testing.T) {
	s, _ := Start(uuid.NewV7(), uuid.NewV7(), uuid.NewV7(), t0, Policy{Idle: 24 * time.Hour, Lifetime: 2 * time.Hour})
	if !s.TokenExpiresAt().Equal(s.ExpiresAt()) {
		t.Fatalf("the token expires at %v, after the session", s.TokenExpiresAt())
	}
}

func TestRefreshReuseGrace(t *testing.T) {
	grace := policy
	grace.ReuseGrace = 10 * time.Second
	appID := uuid.NewV7()
	s, first := Start(uuid.NewV7(), appID, uuid.NewV7(), t0, grace)
	rotation := t0.Add(time.Hour)
	second, err := s.Refresh(appID, current(first), rotation, grace)
	if at, ok := s.Rotated(); err != nil || !ok || !at.Equal(rotation) {
		t.Fatalf("a current token did not rotate the session: %v", err)
	}
	// Within the grace the replaced token gets a new token of its own and
	// replaces nothing, so second still works.
	third, err := s.Refresh(appID, replaced(first, rotation), rotation.Add(9*time.Second), grace)
	if _, ok := s.Rotated(); err != nil || ok || third == second || s.Token() != seal.HashOpaqueToken(third) || s.EndedAt() != nil {
		t.Fatalf("a retry within the grace failed or rotated: %v", err)
	}
	if !s.TokenExpiresAt().Equal(rotation.Add(9*time.Second + grace.Idle)) {
		t.Fatal("the token issued in the grace has the wrong expiry")
	}
	if _, err := s.Refresh(appID, current(second), rotation.Add(9*time.Second), grace); err != nil {
		t.Fatalf("the token the retry raced was refused: %v", err)
	}
	// The grace counts from the replacement, however often it is used.
	if _, err := s.Refresh(appID, replaced(first, rotation), rotation.Add(10*time.Second), grace); !errors.Is(err, ErrInvalidToken) || s.EndedAt() == nil {
		t.Fatal("a token replaced at the edge of the grace did not end the session")
	}

	// A zero grace keeps the strict behaviour.
	s, first = Start(uuid.NewV7(), appID, uuid.NewV7(), t0, policy)
	if _, err := s.Refresh(appID, current(first), rotation, policy); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Refresh(appID, replaced(first, rotation), rotation, policy); !errors.Is(err, ErrInvalidToken) || s.EndedAt() == nil {
		t.Fatal("without a grace an immediate reuse kept the session")
	}
}

// A sign-on is kept alive by visits, and has no token to refresh.
func TestSignOn(t *testing.T) {
	now := time.Now()
	p := Policy{Idle: time.Hour, Lifetime: 90 * time.Minute}
	s, token := Start(uuid.New(), uuid.New(), uuid.New(), now, p)
	if err := s.Visit(now, p); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("visiting an app's session: %v", err)
	}
	s.MakeSignOn()
	presented := Presented{Digest: seal.HashOpaqueToken(token)}
	if _, err := s.Refresh(s.AppID(), presented, now, p); !errors.Is(err, ErrInvalidToken) || s.EndedAt() != nil {
		t.Errorf("refreshing a sign-on: %v", err)
	}
	if err := s.Visit(now.Add(50*time.Minute), p); err != nil || !s.TokenExpiresAt().Equal(now.Add(90*time.Minute)) {
		t.Errorf("visit: %v, until %v", err, s.TokenExpiresAt())
	}
	if err := s.Visit(now.Add(90*time.Minute), p); !errors.Is(err, ErrInvalidToken) {
		t.Errorf("visiting past the lifetime: %v", err)
	}
}

// A session started on an earlier sign-on was authenticated then.
func TestAuthenticatedAt(t *testing.T) {
	now := time.Now()
	s, _ := Start(uuid.New(), uuid.New(), uuid.New(), now, Policy{Idle: time.Hour, Lifetime: time.Hour})
	if !s.AuthenticatedAt().Equal(now) {
		t.Errorf("a new session: %v", s.AuthenticatedAt())
	}
	s.AuthenticatedOn(now.Add(-time.Hour))
	if !s.AuthenticatedAt().Equal(now.Add(-time.Hour)) {
		t.Errorf("on an earlier sign-on: %v", s.AuthenticatedAt())
	}
}
