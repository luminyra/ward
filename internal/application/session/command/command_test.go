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

func (r users) Lock(ctx context.Context, id uuid.UUID) (*user.User, error) { return r.Get(ctx, id) }

// Tx runs fn without rolling anything back.
func (r users) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (r users) add(address, hash string, status user.Status) *user.User {
	u := user.Restore(uuid.NewV7(), appID, user.RestoreEmail(address), "", hash, status, nil, now)
	r[u.ID()] = u
	return u
}

// sessions keeps every token a session issued with when it was replaced,
// like the real repository. fn runs with a context marked as inside the
// update.
type sessions struct {
	byToken  map[token.Digest]*session.Session
	replaced map[token.Digest]time.Time
	holding  bool
}

type inUpdate struct{}

func (r *sessions) Add(_ context.Context, s *session.Session) error {
	r.byToken[s.Token()] = s
	return nil
}

func (r *sessions) UpdateByToken(ctx context.Context, digest token.Digest, fn func(context.Context, *session.Session, session.Presented) error) error {
	s, ok := r.byToken[digest]
	if !ok {
		return session.ErrInvalidToken
	}
	presented := session.Presented{Digest: digest}
	if at, ok := r.replaced[digest]; ok {
		presented.ReplacedAt = &at
	}
	before := s.Token()
	r.holding = true
	err := fn(context.WithValue(ctx, inUpdate{}, true), s, presented)
	r.holding = false
	if s.Token() != before {
		if at, ok := s.Rotated(); ok {
			for d, other := range r.byToken {
				if _, done := r.replaced[d]; other == s && !done {
					r.replaced[d] = at
				}
			}
		}
		r.byToken[s.Token()] = s
	}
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
	f := &fixture{users: users{}, sessions: &sessions{byToken: map[token.Digest]*session.Session{}, replaced: map[token.Digest]time.Time{}}, hasher: &hasher{}}
	c := clock.Fixed(at)
	f.login = command.NewLoginHandler(f.users, f.sessions, f.hasher, issuer{}, f.users, policy, c)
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
	failing := command.NewLoginHandler(f.users, f.sessions, f.hasher, issuer{fail: true}, f.users, policy, clock.Fixed(now))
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

// pooledUsers stands for a pool with one connection: while sessions holds
// it, a read must join the session's update.
type pooledUsers struct {
	users
	sessions *sessions
}

func (r pooledUsers) Get(ctx context.Context, id uuid.UUID) (*user.User, error) {
	if r.sessions.holding && ctx.Value(inUpdate{}) == nil {
		return nil, errors.New("no free connection")
	}
	return r.users.Get(ctx, id)
}

func TestRefreshReadsTheUserInTheSessionUpdate(t *testing.T) {
	f := setup(now)
	f.users.add("ada@example.test", "hashed:pw", user.Active)
	first, err := f.login.Handle(t.Context(), command.LoginCommand{AppID: appID, Email: "ada@example.test", Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	refresh := command.NewRefreshHandler(pooledUsers{f.users, f.sessions}, f.sessions, issuer{}, policy, clock.Fixed(now))
	if _, err := refresh.Handle(t.Context(), command.RefreshCommand{AppID: appID, RefreshToken: first.RefreshToken}); err != nil {
		t.Fatalf("refresh read the user outside the session's update: %v", err)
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

// manual is a clock that tests move by hand.
type manual struct{ now time.Time }

func (c *manual) Now() time.Time { return c.now }

func TestRefreshReuseGrace(t *testing.T) {
	grace := policy
	grace.ReuseGrace = 10 * time.Second
	setupGrace := func(t *testing.T) (*fixture, *manual, *command.RefreshHandler, command.Tokens) {
		f := setup(now)
		f.users.add("ada@example.test", "hashed:pw", user.Active)
		clk := &manual{now: now}
		login := command.NewLoginHandler(f.users, f.sessions, f.hasher, issuer{}, f.users, grace, clk)
		first, err := login.Handle(t.Context(), command.LoginCommand{AppID: appID, Email: "ada@example.test", Password: "pw"})
		if err != nil {
			t.Fatal(err)
		}
		return f, clk, command.NewRefreshHandler(f.users, f.sessions, issuer{}, grace, clk), first
	}
	refreshWith := func(t *testing.T, h *command.RefreshHandler, tokens command.Tokens) (command.Tokens, error) {
		return h.Handle(t.Context(), command.RefreshCommand{AppID: appID, RefreshToken: tokens.RefreshToken})
	}
	ended := func(f *fixture, tokens command.Tokens) bool {
		return f.sessions.byToken[token.Hash(tokens.RefreshToken)].EndedAt() != nil
	}

	t.Run("a lost response is retried", func(t *testing.T) {
		f, clk, refresh, first := setupGrace(t)
		clk.now = now.Add(time.Hour)
		if _, err := refreshWith(t, refresh, first); err != nil { // its response is lost
			t.Fatal(err)
		}
		clk.now = clk.now.Add(5 * time.Second)
		retried, err := refreshWith(t, refresh, first)
		if err != nil || ended(f, first) {
			t.Fatalf("the retry within the grace failed: %v", err)
		}
		clk.now = clk.now.Add(time.Hour)
		if _, err := refreshWith(t, refresh, retried); err != nil || ended(f, first) {
			t.Fatalf("the retried token did not keep the session: %v", err)
		}
	})

	t.Run("tabs refresh at once", func(t *testing.T) {
		f, clk, refresh, first := setupGrace(t)
		clk.now = now.Add(time.Hour)
		a, errA := refreshWith(t, refresh, first)
		b, errB := refreshWith(t, refresh, first)
		if errA != nil || errB != nil || a.RefreshToken == b.RefreshToken {
			t.Fatalf("concurrent refreshes: %v, %v", errA, errB)
		}
		// The shared cookie keeps either token; both work.
		for _, cookie := range []command.Tokens{a, b} {
			if f.sessions.replaced[token.Hash(cookie.RefreshToken)] != (time.Time{}) {
				t.Fatal("a token of the race is not current")
			}
		}
		clk.now = clk.now.Add(time.Minute)
		next, err := refreshWith(t, refresh, a)
		if err != nil {
			t.Fatal(err)
		}
		// Using one replaced the other, which is now as old as any token.
		clk.now = clk.now.Add(time.Minute)
		if _, err := refreshWith(t, refresh, b); !errors.Is(err, session.ErrInvalidToken) || !ended(f, next) {
			t.Fatalf("the other token of the race outlived the grace: %v", err)
		}
	})

	t.Run("a replay after the grace ends the session", func(t *testing.T) {
		f, clk, refresh, first := setupGrace(t)
		clk.now = now.Add(time.Hour)
		second, err := refreshWith(t, refresh, first)
		if err != nil {
			t.Fatal(err)
		}
		clk.now = clk.now.Add(10 * time.Second)
		if _, err := refreshWith(t, refresh, first); !errors.Is(err, session.ErrInvalidToken) {
			t.Fatalf("got %v, want ErrInvalidToken", err)
		}
		if _, err := refreshWith(t, refresh, second); !errors.Is(err, session.ErrInvalidToken) || !ended(f, first) {
			t.Fatal("the replay did not end the session")
		}
	})

	// A thief who uses a stolen token within the grace gets a working token
	// alongside the owner's. Nothing is revoked until the next rotation:
	// whichever of them refreshes first replaces the other's token, and
	// that token's next use after the grace ends the session for both.
	t.Run("a token stolen and used within the grace", func(t *testing.T) {
		f, clk, refresh, first := setupGrace(t)
		clk.now = now.Add(time.Hour)
		owner, err := refreshWith(t, refresh, first)
		if err != nil {
			t.Fatal(err)
		}
		clk.now = clk.now.Add(3 * time.Second)
		thief, err := refreshWith(t, refresh, first)
		if err != nil || ended(f, first) {
			t.Fatalf("the stolen token within the grace: %v", err)
		}
		clk.now = clk.now.Add(time.Minute)
		thief, err = refreshWith(t, refresh, thief)
		if err != nil {
			t.Fatalf("the thief's token: %v", err)
		}
		clk.now = clk.now.Add(15 * time.Minute)
		if _, err := refreshWith(t, refresh, owner); !errors.Is(err, session.ErrInvalidToken) || !ended(f, first) {
			t.Fatalf("the owner's next refresh did not end the session: %v", err)
		}
		if _, err := refreshWith(t, refresh, thief); !errors.Is(err, session.ErrInvalidToken) {
			t.Fatal("the thief kept the session after it ended")
		}
	})

	t.Run("a zero grace keeps the strict behaviour", func(t *testing.T) {
		f := setup(now)
		f.users.add("ada@example.test", "hashed:pw", user.Active)
		first, _ := f.login.Handle(t.Context(), command.LoginCommand{AppID: appID, Email: "ada@example.test", Password: "pw"})
		if _, err := f.refresh.Handle(t.Context(), command.RefreshCommand{AppID: appID, RefreshToken: first.RefreshToken}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.refresh.Handle(t.Context(), command.RefreshCommand{AppID: appID, RefreshToken: first.RefreshToken}); !errors.Is(err, session.ErrInvalidToken) || !ended(f, first) {
			t.Fatal("an immediate reuse kept the session")
		}
	})
}

// stored returns copies of users, as a database does.
type stored struct{ users }

func (r stored) FindByEmail(ctx context.Context, appID uuid.UUID, email user.Email) (*user.User, error) {
	u, err := r.users.FindByEmail(ctx, appID, email)
	if err != nil {
		return nil, err
	}
	c := *u
	return &c, nil
}

// meanwhile runs then after each password check, standing for what commits
// while the slow hash runs.
type meanwhile struct {
	hasher
	then func()
}

func (h *meanwhile) Verify(ctx context.Context, password, encoded string) (bool, bool, error) {
	matched, rehash, err := h.hasher.Verify(ctx, password, encoded)
	h.then()
	return matched, rehash, err
}

func TestLoginLosesToAChangeMadeWhileItChecks(t *testing.T) {
	for _, tc := range []struct {
		name, hash string
		change     func(r users, id uuid.UUID)
		signsIn    bool
		want       string
	}{
		{
			name: "a reset", hash: "hashed:pw", want: "hashed:new",
			change: func(r users, id uuid.UUID) { _ = r[id].ChangePassword("hashed:new") },
		},
		{
			// The upgrade of an outdated hash must not undo the reset.
			name: "a reset of an outdated hash", hash: "old:pw", want: "hashed:new",
			change: func(r users, id uuid.UUID) { _ = r[id].ChangePassword("hashed:new") },
		},
		{
			name: "another sign-in upgrading the hash", hash: "old:pw", want: "hashed:pw", signsIn: true,
			change: func(r users, id uuid.UUID) { _ = r[id].ChangePassword("hashed:pw") },
		},
		{
			name: "disabling the account", hash: "hashed:pw", want: "hashed:pw",
			change: func(r users, id uuid.UUID) {
				r[id] = user.Restore(id, appID, r[id].Email(), "", "hashed:pw", user.Disabled, nil, now)
			},
		},
		{
			name: "deleting the account", hash: "hashed:pw",
			change: func(r users, id uuid.UUID) { delete(r, id) },
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := setup(now)
			u := f.users.add("ada@example.test", tc.hash, user.Active)
			id := u.ID()
			changed := false
			h := &meanwhile{then: func() {
				if !changed {
					changed = true
					tc.change(f.users, id)
				}
			}}
			login := command.NewLoginHandler(stored{f.users}, f.sessions, h, issuer{}, f.users, policy, clock.Fixed(now))
			_, err := login.Handle(t.Context(), command.LoginCommand{AppID: appID, Email: "ada@example.test", Password: "pw"})
			if tc.signsIn && (err != nil || len(f.sessions.byToken) != 1) {
				t.Fatalf("got %v, want a session", err)
			}
			if !tc.signsIn && (!errors.Is(err, session.ErrInvalidCredentials) || len(f.sessions.byToken) != 0) {
				t.Fatalf("got %v and %d sessions, want ErrInvalidCredentials and none", err, len(f.sessions.byToken))
			}
			if current, ok := f.users[id]; ok && current.PasswordHash() != tc.want {
				t.Fatalf("the hash is %q, want %q", current.PasswordHash(), tc.want)
			}
		})
	}
}
