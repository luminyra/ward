package command_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/session/command"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/ward/pkg/token"
)

var (
	now    = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	policy = session.Policy{Idle: 24 * time.Hour, Lifetime: 72 * time.Hour}
	appID  = uuid.NewV7()
)

type users map[uuid.UUID]*user.User

func (r users) Add(context.Context, *user.User) error { return errors.New("not used") }

func (r users) Get(_ context.Context, id uuid.UUID) (*user.User, error) {
	if u, ok := r[id]; ok {
		return u, nil
	}
	return nil, user.ErrNotFound
}

func (r users) FindByEmail(_ context.Context, appID uuid.UUID, email user.Email) (*user.User, error) {
	if email.String() == "broken@example.test" {
		return nil, errors.New("database down")
	}
	for _, u := range r {
		if u.AppID() == appID && strings.EqualFold(u.Email().String(), email.String()) {
			return u, nil
		}
	}
	return nil, user.ErrNotFound
}

func (r users) Update(ctx context.Context, id uuid.UUID, fn func(*user.User) error) error {
	u, err := r.Get(ctx, id)
	if err != nil {
		return err
	}
	return fn(u)
}

func (r users) add(address, hash string, status user.Status) *user.User {
	u := user.Restore(uuid.NewV7(), appID, user.RestoreEmail(address), "", hash, status, nil, now)
	r[u.ID()] = u
	return u
}

// sessions keeps every token a session issued, like the real repository.
type sessions struct {
	byToken map[token.Digest]*session.Session
}

func (r *sessions) Add(_ context.Context, s *session.Session) error {
	r.byToken[s.Token()] = s
	return nil
}

func (r *sessions) UpdateByToken(_ context.Context, digest token.Digest, fn func(*session.Session) error) error {
	s, ok := r.byToken[digest]
	if !ok {
		return session.ErrInvalidToken
	}
	err := fn(s)
	r.byToken[s.Token()] = s
	return err
}

func (r *sessions) EndAllOfUser(context.Context, uuid.UUID, time.Time) error { return nil }

// hasher accepts "hashed:" + password, and asks for a rehash of "old:" +
// password.
type hasher struct{ verified int }

// Hash fails once ctx is done, as a hasher waiting for capacity does.
func (h *hasher) Hash(ctx context.Context, password string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return "hashed:" + password, nil
}

func (h *hasher) Verify(_ context.Context, password, encoded string) (bool, bool, error) {
	h.verified++
	switch encoded {
	case "hashed:" + password:
		return true, false, nil
	case "old:" + password:
		return true, true, nil
	case "garbled":
		return false, false, errors.New("invalid hash")
	}
	return false, false, nil
}

type issuer struct{ fail bool }

func (i issuer) Issue(_ context.Context, t command.AccessToken) (string, time.Time, error) {
	if i.fail {
		return "", time.Time{}, errors.New("signer down")
	}
	return "jwt:" + t.UserID.String() + ":" + t.SessionID.String(), now.Add(15 * time.Minute), nil
}

type fixture struct {
	users    users
	sessions *sessions
	hasher   *hasher
	login    *command.LoginHandler
	refresh  *command.RefreshHandler
	logout   *command.LogoutHandler
}

func setup(at time.Time) *fixture {
	f := &fixture{users: users{}, sessions: &sessions{byToken: map[token.Digest]*session.Session{}}, hasher: &hasher{}}
	c := clock.Fixed(at)
	f.login = command.NewLoginHandler(f.users, f.sessions, f.hasher, issuer{}, policy, c)
	f.refresh = command.NewRefreshHandler(f.users, f.sessions, issuer{}, policy, c)
	f.logout = command.NewLogoutHandler(f.sessions, c)
	return f
}

func TestLogin(t *testing.T) {
	f := setup(now)
	ada := f.users.add("ada@example.test", "hashed:correct horse battery", user.Active)
	tokens, err := f.login.Handle(t.Context(), command.LoginCommand{AppID: appID, Email: "ADA@example.test", Password: "correct horse battery"})
	if err != nil {
		t.Fatal(err)
	}
	s := f.sessions.byToken[token.Hash(tokens.RefreshToken)]
	if s == nil || s.UserID() != ada.ID() || s.AppID() != appID {
		t.Fatal("the refresh token does not belong to a session of the user")
	}
	if tokens.AccessToken != "jwt:"+ada.ID().String()+":"+s.ID().String() || !tokens.RefreshTokenExpiresAt.Equal(now.Add(policy.Idle)) {
		t.Fatalf("got %+v", tokens)
	}

	f.users.add("off@example.test", "hashed:correct horse battery", user.Disabled)
	for name, cmd := range map[string]command.LoginCommand{
		"wrong password":   {AppID: appID, Email: "ada@example.test", Password: "wrong horse battery"},
		"unknown address":  {AppID: appID, Email: "nobody@example.test", Password: "correct horse battery"},
		"other app":        {AppID: uuid.NewV7(), Email: "ada@example.test", Password: "correct horse battery"},
		"disabled account": {AppID: appID, Email: "off@example.test", Password: "correct horse battery"},
	} {
		before := f.hasher.verified
		if _, err := f.login.Handle(t.Context(), cmd); !errors.Is(err, session.ErrInvalidCredentials) {
			t.Errorf("%s: got %v, want ErrInvalidCredentials", name, err)
		}
		if f.hasher.verified != before+1 {
			t.Errorf("%s: the password was not checked once", name)
		}
	}

	_, err = f.login.Handle(t.Context(), command.LoginCommand{AppID: appID, Email: "nope"})
	var ve *veto.Error
	if !errors.As(err, &ve) || len(ve.Violations) != 2 {
		t.Fatalf("got %v, want violations for email and password", err)
	}
}

func TestLoginUpgradesOldHashes(t *testing.T) {
	f := setup(now)
	ada := f.users.add("ada@example.test", "old:correct horse battery", user.Active)
	if _, err := f.login.Handle(t.Context(), command.LoginCommand{AppID: appID, Email: "ada@example.test", Password: "correct horse battery"}); err != nil {
		t.Fatal(err)
	}
	if ada.PasswordHash() != "hashed:correct horse battery" {
		t.Fatal("the outdated hash was kept")
	}
}

func TestLoginFailures(t *testing.T) {
	f := setup(now)
	f.users.add("garbled@example.test", "garbled", user.Active)
	for _, address := range []string{"broken@example.test", "garbled@example.test"} {
		_, err := f.login.Handle(t.Context(), command.LoginCommand{AppID: appID, Email: address, Password: "x"})
		if err == nil || errors.Is(err, session.ErrInvalidCredentials) {
			t.Errorf("%s: got %v, want the failure", address, err)
		}
	}
	f.users.add("ada@example.test", "hashed:pw", user.Active)
	failing := command.NewLoginHandler(f.users, f.sessions, f.hasher, issuer{fail: true}, policy, clock.Fixed(now))
	if _, err := failing.Handle(t.Context(), command.LoginCommand{AppID: appID, Email: "ada@example.test", Password: "pw"}); err == nil {
		t.Fatal("a signer failure was hidden")
	}
}

func TestRefreshAndLogout(t *testing.T) {
	f := setup(now)
	ada := f.users.add("ada@example.test", "hashed:pw", user.Active)
	first, err := f.login.Handle(t.Context(), command.LoginCommand{AppID: appID, Email: "ada@example.test", Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	refresh := command.NewRefreshHandler(f.users, f.sessions, issuer{}, policy, clock.Fixed(now.Add(time.Hour)))
	second, err := refresh.Handle(t.Context(), command.RefreshCommand{AppID: appID, RefreshToken: first.RefreshToken})
	if err != nil || second.RefreshToken == first.RefreshToken || !second.RefreshTokenExpiresAt.Equal(now.Add(25*time.Hour)) {
		t.Fatalf("refresh: %+v, %v", second, err)
	}
	for name, cmd := range map[string]command.RefreshCommand{
		"empty token":   {AppID: appID},
		"unknown token": {AppID: appID, RefreshToken: "nope"},
		"other app":     {AppID: uuid.NewV7(), RefreshToken: second.RefreshToken},
	} {
		if _, err := refresh.Handle(t.Context(), cmd); !errors.Is(err, session.ErrInvalidToken) {
			t.Errorf("%s: got %v, want ErrInvalidToken", name, err)
		}
	}
	// Reusing the first token ends the session, so the second fails too.
	if _, err := refresh.Handle(t.Context(), command.RefreshCommand{AppID: appID, RefreshToken: first.RefreshToken}); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatal("a reused token was accepted")
	}
	if _, err := refresh.Handle(t.Context(), command.RefreshCommand{AppID: appID, RefreshToken: second.RefreshToken}); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatal("the session survived the reuse of its token")
	}

	// A disabled user loses the session at the next refresh.
	third, _ := f.login.Handle(t.Context(), command.LoginCommand{AppID: appID, Email: "ada@example.test", Password: "pw"})
	f.users[ada.ID()] = user.Restore(ada.ID(), appID, ada.Email(), "", "hashed:pw", user.Disabled, nil, now)
	if _, err := refresh.Handle(t.Context(), command.RefreshCommand{AppID: appID, RefreshToken: third.RefreshToken}); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatal("a disabled user refreshed a session")
	}
	if f.sessions.byToken[token.Hash(third.RefreshToken)].EndedAt() == nil {
		t.Fatal("the disabled user's session did not end")
	}

	// Logout ends only the app's own session and never fails on a token.
	delete(f.users, ada.ID())
	f.users.add("bob@example.test", "hashed:pw", user.Active)
	bob, _ := f.login.Handle(t.Context(), command.LoginCommand{AppID: appID, Email: "bob@example.test", Password: "pw"})
	for _, cmd := range []command.LogoutCommand{
		{AppID: appID},
		{AppID: appID, RefreshToken: "nope"},
		{AppID: uuid.NewV7(), RefreshToken: bob.RefreshToken},
	} {
		if err := f.logout.Handle(t.Context(), cmd); err != nil {
			t.Fatal(err)
		}
	}
	s := f.sessions.byToken[token.Hash(bob.RefreshToken)]
	if s.EndedAt() != nil {
		t.Fatal("another app ended the session")
	}
	if err := f.logout.Handle(t.Context(), command.LogoutCommand{AppID: appID, RefreshToken: bob.RefreshToken}); err != nil || s.EndedAt() == nil {
		t.Fatal("logout did not end the session")
	}
}

// A request that gives up while the decoy is made does not break the
// unknown-address path for the requests after it.
func TestLoginDecoySurvivesACancelledRequest(t *testing.T) {
	f := setup(now)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.login.Handle(gone, command.LoginCommand{AppID: appID, Email: "nobody@example.test", Password: "pw"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled request: %v", err)
	}
	if _, err := f.login.Handle(t.Context(), command.LoginCommand{AppID: appID, Email: "nobody@example.test", Password: "pw"}); !errors.Is(err, session.ErrInvalidCredentials) {
		t.Fatalf("got %v after a cancelled request, want ErrInvalidCredentials", err)
	}
}
