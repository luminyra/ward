package session

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
)

func TestTimes(t *testing.T) {
	day := 24 * time.Hour
	for _, tc := range []struct {
		times Times
		bad   []string
	}{
		{Times{}, nil},
		{Times{Idle: time.Hour, Lifetime: time.Hour}, nil},
		{Times{Idle: 365 * day, Lifetime: 365 * day}, nil},
		{Times{Idle: day}, []string{"lifetime"}},
		{Times{Lifetime: day}, []string{"idle"}},
		{Times{Idle: 2 * day, Lifetime: day}, []string{"lifetime"}},
		{Times{Idle: day, Lifetime: 366 * day}, []string{"lifetime"}},
		{Times{Idle: day + time.Second, Lifetime: 2 * day}, []string{"idle"}},
	} {
		var fields []string
		if invalid, ok := errors.AsType[*veto.Error](tc.times.Validate()); ok {
			for _, v := range invalid.Violations {
				fields = append(fields, v.Field)
			}
		}
		if len(fields) != len(tc.bad) || len(fields) > 0 && fields[0] != tc.bad[0] {
			t.Errorf("%+v: got %v, want %v", tc.times, fields, tc.bad)
		}
	}
	if got := policy.For(Times{}); got != policy {
		t.Errorf("an app without times has %+v", got)
	}
}

// A lifetime that an app shortens ends the sessions that started before, and
// one that it lengthens leaves them as they are.
func TestRefreshUnderChangedTimes(t *testing.T) {
	appID := uuid.NewV7()
	start := func() (*Session, string) { return Start(uuid.NewV7(), appID, uuid.NewV7(), t0, policy) }

	s, plain := start()
	shorter := policy.For(Times{Idle: 2 * time.Hour, Lifetime: 12 * time.Hour})
	next, err := s.Refresh(appID, current(plain), t0.Add(11*time.Hour), shorter)
	if err != nil || !s.ExpiresAt().Equal(t0.Add(12*time.Hour)) || !s.TokenExpiresAt().Equal(t0.Add(12*time.Hour)) {
		t.Fatalf("refreshed in time: %v, to %s and %s", err, s.ExpiresAt(), s.TokenExpiresAt())
	}
	if _, err := s.Refresh(appID, current(next), t0.Add(12*time.Hour), shorter); !errors.Is(err, ErrInvalidToken) {
		t.Fatalf("refreshed after the shorter lifetime: %v", err)
	}

	s, plain = start()
	if _, err := s.Refresh(appID, current(plain), t0.Add(13*time.Hour), shorter); !errors.Is(err, ErrInvalidToken) || s.Open(t0.Add(13*time.Hour)) {
		t.Fatalf("a session older than the new lifetime: %v, open %t", err, s.Open(t0.Add(13*time.Hour)))
	}

	s, plain = start()
	longer := policy.For(Times{Idle: 48 * time.Hour, Lifetime: 720 * time.Hour})
	if _, err := s.Refresh(appID, current(plain), t0.Add(time.Hour), longer); err != nil ||
		!s.ExpiresAt().Equal(t0.Add(policy.Lifetime)) || !s.TokenExpiresAt().Equal(t0.Add(49*time.Hour)) {
		t.Fatalf("under a longer lifetime: %v, to %s and %s", err, s.ExpiresAt(), s.TokenExpiresAt())
	}
}
