package sessions_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

// verifier reads the token "good" as who, and no other.
type verifier struct {
	who session.Identity
}

func (v verifier) Verify(_ context.Context, token string) (session.Identity, error) {
	if token != "good" {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	return v.who, nil
}

// twoSessions signs ada in twice and returns a service that knows her by the
// token "good" for the first.
func twoSessions(t *testing.T) (*fixture, *sessions.Service, session.Identity, uuid.UUID) {
	t.Helper()
	f := setup(now)
	ada := f.users.add("ada@example.test", "hashed:pw", user.Active)
	var ids []uuid.UUID
	for range 2 {
		if _, err := f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "pw"}); err != nil {
			t.Fatal(err)
		}
		all := f.sessions.all()
		ids = append(ids, all[len(all)-1].ID())
	}
	who := session.Identity{AppID: appID, UserID: ada.ID(), SessionID: ids[0]}
	s := f.serviceWith(policy, clock.Fixed(now))
	s.Verifier = verifier{who}
	return f, s, who, ids[1]
}

func TestAuthenticate(t *testing.T) {
	f, s, who, _ := twoSessions(t)
	if got, err := s.Authenticate(t.Context(), "good", nil); err != nil || got != who {
		t.Fatalf("got %+v, %v", got, err)
	}
	invalid := func(name string) {
		t.Helper()
		if _, err := s.Authenticate(t.Context(), "good", nil); !errors.Is(err, session.ErrInvalidAccessToken) {
			t.Errorf("%s: got %v, want ErrInvalidAccessToken", name, err)
		}
	}
	if _, err := s.Authenticate(t.Context(), "bad", nil); !errors.Is(err, session.ErrInvalidAccessToken) {
		t.Fatalf("a bad token: %v", err)
	}
	for name, claimed := range map[string]session.Identity{
		"no such session": {AppID: who.AppID, UserID: who.UserID, SessionID: uuid.NewV7()},
		"another user's":  {AppID: who.AppID, UserID: uuid.NewV7(), SessionID: who.SessionID},
		"another app's":   {AppID: uuid.NewV7(), UserID: who.UserID, SessionID: who.SessionID},
	} {
		s.Verifier = verifier{claimed}
		invalid(name)
	}
	s.Verifier = verifier{who}

	f.sessions.broken = true
	if _, err := s.Authenticate(t.Context(), "good", nil); err == nil || errors.Is(err, session.ErrInvalidAccessToken) {
		t.Fatalf("a failing store: %v", err)
	}
	f.sessions.broken = false
	s.Users = brokenUsers{f.users}
	if _, err := s.Authenticate(t.Context(), "good", nil); err == nil || errors.Is(err, session.ErrInvalidAccessToken) {
		t.Fatalf("a failing user store: %v", err)
	}
	s.Users = f.users

	enabled := f.users[who.UserID]
	f.users[who.UserID] = user.Restore(who.UserID, appID, enabled.Claims(), "", "hashed:pw", user.Disabled, now)
	invalid("a disabled account")
	delete(f.users, who.UserID)
	invalid("a deleted account")
	f.users[who.UserID] = enabled
	s.Clock = clock.Fixed(now.Add(policy.Idle))
	invalid("an expired session")
}

type brokenUsers struct{ users }

func (brokenUsers) Get(context.Context, uuid.UUID) (*user.User, error) {
	return nil, errors.New("database down")
}

func TestOwnSessions(t *testing.T) {
	_, s, who, other := twoSessions(t)
	open := func() []uuid.UUID {
		t.Helper()
		found, err := s.OpenSessions(t.Context(), who)
		if err != nil {
			t.Fatal(err)
		}
		var ids []uuid.UUID
		for _, f := range found {
			ids = append(ids, f.ID())
		}
		return ids
	}
	if len(open()) != 2 {
		t.Fatal("both sessions should be open")
	}
	stranger := session.Identity{AppID: appID, UserID: uuid.NewV7()}
	if err := s.Revoke(t.Context(), stranger, other); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("another user's session: %v", err)
	}
	if err := s.Revoke(t.Context(), who, other); err != nil || len(open()) != 1 {
		t.Fatalf("revoke: %v", err)
	}
	if err := s.Revoke(t.Context(), who, other); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("revoking twice: %v", err)
	}
	if err := s.RevokeAll(t.Context(), who); err != nil || len(open()) != 0 {
		t.Fatalf("revoke all: %v", err)
	}
	if _, err := s.Authenticate(t.Context(), "good", nil); !errors.Is(err, session.ErrInvalidAccessToken) {
		t.Fatal("the access token outlived its session")
	}
}

func TestSessionHistoryAndClient(t *testing.T) {
	f := setup(now)
	f.users.add("ada@example.test", "hashed:pw", user.Active)
	from := func(ip string) context.Context {
		return activity.WithClient(t.Context(), activity.Client{IP: ip, UserAgent: "browser"})
	}
	recorded := func(want ...activity.Kind) {
		t.Helper()
		if got := f.history.kinds(); !slices.Equal(got, want) {
			t.Fatalf("recorded %v, want %v", got, want)
		}
	}
	login := sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "pw"}
	first, err := f.service.Login(from("203.0.113.1"), login)
	if err != nil {
		t.Fatal(err)
	}
	recorded(activity.SignedIn)
	wrong := login
	wrong.Password = "nope"
	start := time.Now()
	if _, err := f.service.Login(from("203.0.113.1"), wrong); !errors.Is(err, session.ErrInvalidCredentials) {
		t.Fatal(err)
	}
	recorded(activity.SignInFailed)
	if took := time.Since(start); took < 250*time.Millisecond {
		t.Fatalf("a failed sign-in took %v", took)
	}

	// A refresh moves the session's last use.
	later := f.serviceWith(policy, clock.Fixed(now.Add(time.Hour)))
	second, err := later.Refresh(from("198.51.100.9"), appID, first.RefreshToken)
	if err != nil {
		t.Fatal(err)
	}
	s := f.sessions.byToken[seal.HashOpaqueToken(second.RefreshToken)]
	if s.Client() != (activity.Client{IP: "198.51.100.9", UserAgent: "browser"}) || !s.LastUsedAt().Equal(now.Add(time.Hour)) {
		t.Fatalf("got %+v at %v", s.Client(), s.LastUsedAt())
	}
	recorded()
	if _, err := later.Refresh(from("192.0.2.66"), appID, first.RefreshToken); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatal(err)
	}
	recorded(activity.TokenReused)
	// An ended session is not reused twice over, nor signed out again.
	_, _ = later.Refresh(from("192.0.2.66"), appID, first.RefreshToken)
	if err := later.Logout(t.Context(), appID, second.RefreshToken); err != nil {
		t.Fatal(err)
	}
	recorded()

	third, err := f.service.Login(t.Context(), login)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.service.Logout(t.Context(), appID, third.RefreshToken); err != nil {
		t.Fatal(err)
	}
	recorded(activity.SignedIn, activity.SignedOut)

	who := session.Identity{AppID: appID, UserID: s.UserID()}
	fourth, _ := f.service.Login(t.Context(), login)
	if err := f.service.Revoke(t.Context(), who, f.sessions.byToken[seal.HashOpaqueToken(fourth.RefreshToken)].ID()); err != nil {
		t.Fatal(err)
	}
	if err := f.service.RevokeAll(t.Context(), who); err != nil {
		t.Fatal(err)
	}
	recorded(activity.SignedIn, activity.SessionRevoked, activity.SessionsRevoked)

	fifth, _ := f.service.Login(t.Context(), login)
	if _, err := later.Refresh(t.Context(), appID, fifth.RefreshToken); err != nil {
		t.Fatal(err)
	}
	broken := errors.New("broken")
	f.history.err = broken
	for name, err := range map[string]error{
		"sign in":    errorOf(f.service.Login(t.Context(), login)),
		"failed":     errorOf(f.service.Login(t.Context(), wrong)),
		"reuse":      errorOf(later.Refresh(t.Context(), appID, fifth.RefreshToken)),
		"revoke all": f.service.RevokeAll(t.Context(), who),
	} {
		if !errors.Is(err, broken) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}

func errorOf[T any](_ T, err error) error { return err }
