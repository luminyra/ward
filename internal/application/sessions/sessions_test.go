package sessions_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/devicelogin/devicelogintest"
	"github.com/luminyra/ward/internal/domain/factor/factortest"
	"github.com/luminyra/ward/internal/domain/identity/identitytest"
	"github.com/luminyra/ward/internal/domain/org"
	"github.com/luminyra/ward/internal/domain/passkey/passkeytest"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

var (
	now    = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	policy = session.Policy{Idle: 24 * time.Hour, Lifetime: 72 * time.Hour}
	appID  = uuid.NewV7()
	// sharedID shares appID's users, and otherID has users of its own.
	sharedID = uuid.NewV7()
	otherID  = uuid.NewV7()
)

type users map[uuid.UUID]*user.User

func (r users) Add(_ context.Context, u *user.User) error {
	for _, have := range r {
		if have.PoolID() == u.PoolID() && !u.Email().IsZero() && have.Email() == u.Email() {
			return user.ErrEmailTaken
		}
		if have.PoolID() == u.PoolID() && u.Username() != "" && have.Username() == u.Username() {
			return user.ErrUsernameTaken
		}
	}
	r[u.ID()] = u
	return nil
}

func (r users) Get(_ context.Context, id uuid.UUID) (*user.User, error) {
	if u, ok := r[id]; ok {
		return u, nil
	}
	return nil, user.ErrNotFound
}

func (r users) Find(_ context.Context, poolID uuid.UUID, id user.Identifier) (*user.User, error) {
	if id.String() == "broken@example.test" {
		return nil, errors.New("database down")
	}
	for _, u := range r {
		match := func(c user.Claim) bool { return c.Kind() == id.Kind() && c.Key() == id.Key() }
		if u.PoolID() == poolID && slices.ContainsFunc(u.Claims(), match) {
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

func (r users) List(context.Context, uuid.UUID, user.Page) ([]*user.User, error) {
	return nil, errors.New("not used")
}

func (r users) Delete(context.Context, uuid.UUID) error { return errors.New("not used") }

// Tx runs fn without rolling anything back.
func (r users) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (r users) add(address, hash string, status user.Status) *user.User {
	claims := []user.Claim{{Identifier: user.RestoreEmail(address).Identifier()}}
	u := user.Restore(uuid.NewV7(), appID, claims, "", hash, status, now)
	r[u.ID()] = u
	return u
}

// sessions keeps every token a session issued with when it was replaced,
// like the real repository. fn runs with a context marked as inside the
// update.
type repo struct {
	byToken  map[[sha256.Size]byte]*session.Session
	replaced map[[sha256.Size]byte]time.Time
	holding  bool
	broken   bool
}

type inUpdate struct{}

func (r *repo) Add(_ context.Context, s *session.Session) error {
	r.byToken[s.Token()] = s
	return nil
}

func (r *repo) UpdateByToken(ctx context.Context, digest [sha256.Size]byte, fn func(context.Context, *session.Session, session.Presented) error) error {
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

// all returns each session once.
func (r *repo) all() []*session.Session {
	all := slices.Collect(maps.Values(r.byToken))
	slices.SortFunc(all, func(a, b *session.Session) int { return a.ID().Compare(b.ID()) })
	return slices.CompactFunc(all, func(a, b *session.Session) bool { return a.ID() == b.ID() })
}

func (r *repo) Get(_ context.Context, id uuid.UUID) (*session.Session, error) {
	if r.broken {
		return nil, errors.New("database down")
	}
	for _, s := range r.all() {
		if s.ID() == id {
			return s, nil
		}
	}
	return nil, session.ErrNotFound
}

func (r *repo) OpenOfUser(_ context.Context, userID uuid.UUID, now time.Time) ([]*session.Session, error) {
	if r.broken {
		return nil, errors.New("database down")
	}
	return slices.DeleteFunc(r.all(), func(s *session.Session) bool { return s.UserID() != userID || !s.Open(now) }), nil
}

func (r *repo) Update(ctx context.Context, id uuid.UUID, fn func(context.Context, *session.Session) error) error {
	s, err := r.Get(ctx, id)
	if err != nil {
		return err
	}
	return fn(ctx, s)
}

func (r *repo) End(ctx context.Context, userID, id uuid.UUID, now time.Time, reason session.EndReason) (*session.Session, error) {
	s, err := r.Get(ctx, id)
	if err != nil || s.UserID() != userID || !s.Open(now) {
		return nil, session.ErrNotFound
	}
	s.End(now, reason)
	return s, nil
}

func (r *repo) MoveSignOn(_ context.Context, userID, from, to uuid.UUID) error {
	for _, s := range r.all() {
		if s.UserID() == userID && s.SignOnID() == from {
			s.StartFrom(to)
		}
	}
	return nil
}

func (r *repo) EndSignOn(_ context.Context, userID, signOnID uuid.UUID, now time.Time, reason session.EndReason) ([]*session.Session, error) {
	var ended []*session.Session
	for _, s := range r.all() {
		if s.UserID() == userID && (s.ID() == signOnID || s.SignOnID() == signOnID) && s.Open(now) {
			s.End(now, reason)
			ended = append(ended, s)
		}
	}
	return ended, nil
}

func (r *repo) EndAllOfUser(_ context.Context, userID, keep uuid.UUID, now time.Time, reason session.EndReason) ([]*session.Session, error) {
	var ended []*session.Session
	for _, s := range r.all() {
		if s.UserID() == userID && s.ID() != keep && s.Open(now) {
			s.End(now, reason)
			ended = append(ended, s)
		}
	}
	return ended, nil
}

// pushes keeps push tokens for the sessions of repo.
type pushes struct {
	sessions *repo
	kept     []registered
}

type registered struct {
	appID uuid.UUID
	session.PushRegistration
}

func (p *pushes) Put(ctx context.Context, appID uuid.UUID, r session.PushRegistration) ([]session.PushChange, error) {
	if _, err := p.Remove(ctx, r.SessionID, r.Provider, r.SetAt); err != nil {
		return nil, err
	}
	if _, err := p.Drop(ctx, appID, r.Provider, r.Token, r.SetAt); err != nil {
		return nil, err
	}
	p.kept = append(p.kept, registered{appID, r})
	return nil, nil
}

func (p *pushes) Remove(_ context.Context, sessionID uuid.UUID, provider session.PushProvider, _ time.Time) ([]session.PushChange, error) {
	return nil, p.forget(func(k registered) bool {
		return k.SessionID == sessionID && (provider == "" || k.Provider == provider)
	})
}

func (p *pushes) Drop(_ context.Context, appID uuid.UUID, provider session.PushProvider, token string, _ time.Time) ([]session.PushChange, error) {
	return nil, p.forget(func(k registered) bool { return k.appID == appID && k.Provider == provider && k.Token == token })
}

func (p *pushes) forget(match func(registered) bool) error {
	if p.sessions.broken {
		return errors.New("database down")
	}
	p.kept = slices.DeleteFunc(p.kept, match)
	return nil
}

func (p *pushes) OfUser(ctx context.Context, userID uuid.UUID, now time.Time) ([]session.PushRegistration, error) {
	open, err := p.sessions.OpenOfUser(ctx, userID, now)
	if err != nil {
		return nil, err
	}
	var found []session.PushRegistration
	for _, s := range open {
		for _, provider := range session.PushProviders {
			for _, k := range p.kept {
				if k.SessionID == s.ID() && k.Provider == provider {
					found = append(found, k.PushRegistration)
				}
			}
		}
	}
	return found, nil
}

func (r *repo) EndAllOfDeleted(ctx context.Context, userID uuid.UUID, now time.Time) ([]*session.Session, error) {
	return r.EndAllOfUser(ctx, userID, uuid.UUID{}, now, session.UserDeleted)
}

// apps knows the three apps, each with the login policy.
type apps struct {
	policy *session.LoginPolicy
	// providers, if set, are those of every app.
	providers *[]app.Provider
}

func (a apps) Get(_ context.Context, id uuid.UUID) (*app.App, error) {
	if id != appID && id != sharedID && id != otherID {
		return nil, app.ErrNotFound
	}
	found := app.Restore(id, "Shop", nil, app.EmailLinks{}, now)
	if id == sharedID {
		found.JoinPool(appID)
	}
	if a.policy != nil {
		if err := found.SetLoginPolicy(*a.policy); err != nil {
			return nil, err
		}
	}
	if a.providers != nil {
		for _, p := range *a.providers {
			if err := found.SetProvider(p); err != nil {
				return nil, err
			}
		}
	}
	return found, nil
}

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

type issuer struct {
	fail bool
	// last, if set, records the newest claims.
	last *sessions.AccessToken
}

func (i issuer) Issue(_ context.Context, t sessions.AccessToken) (string, time.Time, error) {
	if i.fail {
		return "", time.Time{}, errors.New("signer down")
	}
	if i.last != nil {
		*i.last = t
	}
	return "jwt:" + t.UserID.String() + ":" + t.SessionID.String(), now.Add(15 * time.Minute), nil
}

// history collects the events recorded.
type history struct {
	activity.Repository
	events []*activity.Event
	err    error
}

func (h *history) Add(_ context.Context, e *activity.Event) error {
	if h.err != nil {
		return h.err
	}
	h.events = append(h.events, e)
	return nil
}

// kinds returns what was recorded since the last call.
func (h *history) kinds() []activity.Kind {
	var kinds []activity.Kind
	for _, e := range h.events {
		kinds = append(kinds, e.Kind)
	}
	h.events = nil
	return kinds
}

// grants are the roles of users: in any app, and in the organizations they are
// members of.
type grants struct {
	app     map[uuid.UUID][]string
	members map[[2]uuid.UUID][]string
}

func (g *grants) AppRoles(_ context.Context, _, userID uuid.UUID) ([]string, error) {
	return g.app[userID], nil
}

func (g *grants) MemberRoles(_ context.Context, orgID, userID uuid.UUID) ([]string, error) {
	roles, ok := g.members[[2]uuid.UUID{orgID, userID}]
	if !ok {
		return nil, org.ErrNotMember
	}
	return roles, nil
}

// open lets every call through.
type open struct{}

func (open) Allow(context.Context, *app.App, user.Identifier) error { return nil }

// presented is a refresh token as an app presents it.
type presented struct {
	AppID        uuid.UUID
	RefreshToken string
}

type fixture struct {
	policy    session.LoginPolicy
	users     users
	sessions  *repo
	hasher    *hasher
	history   *history
	factors   *factortest.Memory
	passkeys  *passkeytest.Memory
	links     *identitytest.Memory
	providers []app.Provider
	grants    *grants
	issued    *sessions.AccessToken
	devices   *devicelogintest.Memory
	service   *sessions.Service
}

func setup(at time.Time) *fixture {
	f := &fixture{users: users{}, sessions: &repo{byToken: map[[sha256.Size]byte]*session.Session{}, replaced: map[[sha256.Size]byte]time.Time{}}, hasher: &hasher{}, history: &history{}, factors: factortest.New(), passkeys: passkeytest.NewMemory(), links: identitytest.NewMemory(),
		grants: &grants{app: map[uuid.UUID][]string{}, members: map[[2]uuid.UUID][]string{}}, issued: &sessions.AccessToken{}, devices: devicelogintest.NewMemory()}
	f.service = f.serviceWith(policy, clock.Fixed(at))
	return f
}

// serviceWith returns a service over the fixture with the policy and clock.
func (f *fixture) serviceWith(p session.Policy, c clock.Clock) *sessions.Service {
	return &sessions.Service{
		Users: f.users, Apps: apps{policy: &f.policy, providers: &f.providers}, Sessions: f.sessions, Pushes: &pushes{sessions: f.sessions}, Hasher: f.hasher, Issuer: issuer{last: f.issued}, Roles: f.grants,
		Events: f.history, Throttle: open{}, Factors: f.factors, Pending: f.factors.Pending(), Guesses: &budgets{}, Passkeys: f.passkeys, PasskeyChallenges: f.passkeys.Challenges(), Identities: f.links, Tx: f.users, Policy: p, Clock: c,
		DeviceLogins: f.devices, DeviceThrottle: f.devices,
	}
}

func TestLogin(t *testing.T) {
	f := setup(now)
	ada := f.users.add("ada@example.test", "hashed:correct horse battery", user.Active)
	tokens, err := f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "ADA@example.test", Password: "correct horse battery"})
	if err != nil {
		t.Fatal(err)
	}
	s := f.sessions.byToken[seal.HashOpaqueToken(tokens.RefreshToken)]
	if s == nil || s.UserID() != ada.ID() || s.AppID() != appID {
		t.Fatal("the refresh token does not belong to a session of the user")
	}
	if tokens.AccessToken != "jwt:"+ada.ID().String()+":"+s.ID().String() || !tokens.RefreshTokenExpiresAt.Equal(now.Add(policy.Idle)) {
		t.Fatalf("got %+v", tokens)
	}

	off := f.users.add("off@example.test", "hashed:correct horse battery", user.Active)
	off.Disable(user.Disabling{Until: now.Add(time.Hour)})
	for name, cmd := range map[string]sessions.Credentials{
		"wrong password":  {AppID: appID, Identifier: "ada@example.test", Password: "wrong horse battery"},
		"unknown address": {AppID: appID, Identifier: "nobody@example.test", Password: "correct horse battery"},
		"other app":       {AppID: otherID, Identifier: "ada@example.test", Password: "correct horse battery"},
		"wrong, disabled": {AppID: appID, Identifier: "off@example.test", Password: "wrong horse battery"},
	} {
		before := f.hasher.verified
		_, err := f.service.Login(t.Context(), cmd)
		if _, told := errors.AsType[*session.DisabledError](err); told || !errors.Is(err, session.ErrInvalidCredentials) {
			t.Errorf("%s: got %v, want ErrInvalidCredentials", name, err)
		}
		if f.hasher.verified != before+1 {
			t.Errorf("%s: the password was not checked once", name)
		}
	}
	// Who knows the password hears that the account is disabled.
	_, err = f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "off@example.test", Password: "correct horse battery"})
	if got, ok := errors.AsType[*session.DisabledError](err); !ok || !got.Until.Equal(now.Add(time.Hour)) {
		t.Errorf("a disabled account: %v", err)
	}

	_, err = f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "n"})
	if ve, ok := errors.AsType[*veto.Error](err); !ok || len(ve.Violations) != 2 {
		t.Fatalf("got %v, want violations for identifier and password", err)
	}
}

func TestLoginUpgradesOldHashes(t *testing.T) {
	f := setup(now)
	ada := f.users.add("ada@example.test", "old:correct horse battery", user.Active)
	if _, err := f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "correct horse battery"}); err != nil {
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
		_, err := f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: address, Password: "x"})
		if err == nil || errors.Is(err, session.ErrInvalidCredentials) {
			t.Errorf("%s: got %v, want the failure", address, err)
		}
	}
	f.users.add("ada@example.test", "hashed:pw", user.Active)
	failing := f.serviceWith(policy, clock.Fixed(now))
	failing.Issuer = issuer{fail: true}
	if _, err := failing.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "pw"}); err == nil {
		t.Fatal("a signer failure was hidden")
	}
}

func TestRefreshAndLogout(t *testing.T) {
	f := setup(now)
	ada := f.users.add("ada@example.test", "hashed:pw", user.Active)
	first, err := f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	refresh := f.serviceWith(policy, clock.Fixed(now.Add(time.Hour)))
	second, err := refresh.Refresh(t.Context(), appID, first.RefreshToken)
	if err != nil || second.RefreshToken == first.RefreshToken || !second.RefreshTokenExpiresAt.Equal(now.Add(25*time.Hour)) {
		t.Fatalf("refresh: %+v, %v", second, err)
	}
	for name, cmd := range map[string]presented{
		"empty token":   {AppID: appID},
		"unknown token": {AppID: appID, RefreshToken: "nope"},
		"other app":     {AppID: uuid.NewV7(), RefreshToken: second.RefreshToken},
	} {
		if _, err := refresh.Refresh(t.Context(), cmd.AppID, cmd.RefreshToken); !errors.Is(err, session.ErrInvalidToken) {
			t.Errorf("%s: got %v, want ErrInvalidToken", name, err)
		}
	}
	// Reusing the first token ends the session, so the second fails too.
	if _, err := refresh.Refresh(t.Context(), appID, first.RefreshToken); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatal("a reused token was accepted")
	}
	if _, err := refresh.Refresh(t.Context(), appID, second.RefreshToken); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatal("the session survived the reuse of its token")
	}

	// A disabled user loses the session at the next refresh.
	third, _ := f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "pw"})
	f.users[ada.ID()] = user.Restore(ada.ID(), appID, ada.Claims(), "", "hashed:pw", user.Disabled, now)
	if _, err := refresh.Refresh(t.Context(), appID, third.RefreshToken); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatal("a disabled user refreshed a session")
	}
	if f.sessions.byToken[seal.HashOpaqueToken(third.RefreshToken)].EndedAt() == nil {
		t.Fatal("the disabled user's session did not end")
	}

	// Logout ends only the app's own session and never fails on a token.
	delete(f.users, ada.ID())
	f.users.add("bob@example.test", "hashed:pw", user.Active)
	bob, _ := f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "bob@example.test", Password: "pw"})
	for _, cmd := range []presented{
		{AppID: appID},
		{AppID: appID, RefreshToken: "nope"},
		{AppID: uuid.NewV7(), RefreshToken: bob.RefreshToken},
	} {
		if err := f.service.Logout(t.Context(), cmd.AppID, cmd.RefreshToken); err != nil {
			t.Fatal(err)
		}
	}
	s := f.sessions.byToken[seal.HashOpaqueToken(bob.RefreshToken)]
	if s.EndedAt() != nil {
		t.Fatal("another app ended the session")
	}
	if err := f.service.Logout(t.Context(), appID, bob.RefreshToken); err != nil || s.EndedAt() == nil {
		t.Fatal("logout did not end the session")
	}
}

// pooledUsers stands for a pool with one connection: while sessions holds
// it, a read must join the session's update.
type pooledUsers struct {
	users
	sessions *repo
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
	first, err := f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "pw"})
	if err != nil {
		t.Fatal(err)
	}
	refresh := f.serviceWith(policy, clock.Fixed(now))
	refresh.Users = pooledUsers{f.users, f.sessions}
	if _, err := refresh.Refresh(t.Context(), appID, first.RefreshToken); err != nil {
		t.Fatalf("refresh read the user outside the session's update: %v", err)
	}
}

// A request that gives up while the decoy is made does not break the
// unknown-address path for the requests after it.
func TestLoginDecoySurvivesACancelledRequest(t *testing.T) {
	f := setup(now)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := f.service.Login(gone, sessions.Credentials{AppID: appID, Identifier: "nobody@example.test", Password: "pw"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled request: %v", err)
	}
	if _, err := f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "nobody@example.test", Password: "pw"}); !errors.Is(err, session.ErrInvalidCredentials) {
		t.Fatalf("got %v after a cancelled request, want ErrInvalidCredentials", err)
	}
}

// manual is a clock that tests move by hand.
type manual struct{ now time.Time }

func (c *manual) Now() time.Time { return c.now }

func TestRefreshReuseGrace(t *testing.T) {
	grace := policy
	grace.ReuseGrace = 10 * time.Second
	setupGrace := func(t *testing.T) (*fixture, *manual, *sessions.Service, sessions.Tokens) {
		f := setup(now)
		f.users.add("ada@example.test", "hashed:pw", user.Active)
		clk := &manual{now: now}
		login := f.serviceWith(grace, clk)
		first, err := login.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "pw"})
		if err != nil {
			t.Fatal(err)
		}
		return f, clk, login, first
	}
	refreshWith := func(t *testing.T, h *sessions.Service, tokens sessions.Tokens) (sessions.Tokens, error) {
		return h.Refresh(t.Context(), appID, tokens.RefreshToken)
	}
	ended := func(f *fixture, tokens sessions.Tokens) bool {
		return f.sessions.byToken[seal.HashOpaqueToken(tokens.RefreshToken)].EndedAt() != nil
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
		for _, cookie := range []sessions.Tokens{a, b} {
			if f.sessions.replaced[seal.HashOpaqueToken(cookie.RefreshToken)] != (time.Time{}) {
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
		first, _ := f.service.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "pw"})
		if _, err := f.service.Refresh(t.Context(), appID, first.RefreshToken); err != nil {
			t.Fatal(err)
		}
		if _, err := f.service.Refresh(t.Context(), appID, first.RefreshToken); !errors.Is(err, session.ErrInvalidToken) || !ended(f, first) {
			t.Fatal("an immediate reuse kept the session")
		}
	})
}

// stored returns copies of users, as a database does.
type stored struct{ users }

func (r stored) Find(ctx context.Context, poolID uuid.UUID, id user.Identifier) (*user.User, error) {
	u, err := r.users.Find(ctx, poolID, id)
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
				r[id] = user.Restore(id, appID, r[id].Claims(), "", "hashed:pw", user.Disabled, now)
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
			login := f.serviceWith(policy, clock.Fixed(now))
			login.Users, login.Hasher = stored{f.users}, h
			_, err := login.Login(t.Context(), sessions.Credentials{AppID: appID, Identifier: "ada@example.test", Password: "pw"})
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
