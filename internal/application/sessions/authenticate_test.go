package sessions_test

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/luminyra/ward/internal/application/sessions"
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
		if _, err := f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Email: "ada@example.test", Password: "pw"}); err != nil {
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
	if got, err := s.Authenticate(t.Context(), "good"); err != nil || got != who {
		t.Fatalf("got %+v, %v", got, err)
	}
	invalid := func(name string) {
		t.Helper()
		if _, err := s.Authenticate(t.Context(), "good"); !errors.Is(err, session.ErrInvalidAccessToken) {
			t.Errorf("%s: got %v, want ErrInvalidAccessToken", name, err)
		}
	}
	if _, err := s.Authenticate(t.Context(), "bad"); !errors.Is(err, session.ErrInvalidAccessToken) {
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
	if _, err := s.Authenticate(t.Context(), "good"); err == nil || errors.Is(err, session.ErrInvalidAccessToken) {
		t.Fatalf("a failing store: %v", err)
	}
	f.sessions.broken = false
	s.Users = brokenUsers{f.users}
	if _, err := s.Authenticate(t.Context(), "good"); err == nil || errors.Is(err, session.ErrInvalidAccessToken) {
		t.Fatalf("a failing user store: %v", err)
	}
	s.Users = f.users

	enabled := f.users[who.UserID]
	f.users[who.UserID] = user.Restore(who.UserID, appID, enabled.Email(), "", "hashed:pw", user.Disabled, nil, now)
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
		found, err := s.Open(t.Context(), who)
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
	if _, err := s.Authenticate(t.Context(), "good"); !errors.Is(err, session.ErrInvalidAccessToken) {
		t.Fatal("the access token outlived its session")
	}
}
