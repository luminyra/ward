package oidc

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/adapter/jwt"
	"github.com/luminyra/ward/internal/application/federation"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/internal/port/rpc"
	"github.com/luminyra/ward/pkg/clock"
)

const (
	redirect = "https://shop.test/cb"
	secret   = "sk_+ :%"
)

type fixture struct {
	Apps
	SignIns
	Federation
	Accounts
	a                                                      *app.App
	ss                                                     *session.Session
	queries, signOuts, revoked, returned, released, linked int
	deny, cached, signedOut                                bool
	started                                                []federation.Start
	signInError                                            error
}

func setup(t *testing.T) (*Provider, *fixture) {
	t.Helper()
	now := time.Now()
	a, err := app.New(uuid.NewV7(), "shop", now)
	if err != nil {
		t.Fatal(err)
	}
	if err := a.SetRedirects(app.Redirects{URIs: []string{redirect}, PostLogoutURIs: []string{redirect}}); err != nil {
		t.Fatal(err)
	}
	if err := a.SetProvider(app.Provider{ID: "oidc", Name: "Test", Issuer: "https://id.test", ClientID: "app", ClientSecret: "secret"}); err != nil {
		t.Fatal(err)
	}
	ss, _ := session.Start(uuid.NewV7(), a.ID(), uuid.NewV7(), now.Add(-time.Minute), session.Policy{Idle: time.Hour, Lifetime: time.Hour})
	f := &fixture{a: a, ss: ss}
	messages, err := rpc.Translations()
	if err != nil {
		t.Fatal(err)
	}
	p, err := New(Config{Issuer: "https://auth.test", Apps: f, SignIns: f, Accounts: f, Federation: f, Hints: f, Lifetime: 90 * 24 * time.Hour, Messages: messages, Clients: f, Clock: clock.Fixed(now), Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	return p, f
}

func (f *fixture) Allow(string) bool { return !f.deny }
func (f *fixture) App(_ context.Context, id uuid.UUID) (*app.App, error) {
	f.queries++
	if id != f.a.ID() {
		return nil, app.ErrNotFound
	}
	return f.a, nil
}
func (f *fixture) CachedApp(id uuid.UUID) (*app.App, bool) { return f.a, f.cached && id == f.a.ID() }
func (f *fixture) CachedSecretKey(key string) (*app.App, bool) {
	if key == "known" {
		return f.a, true
	}
	return nil, false
}
func (f *fixture) BySecretKey(_ context.Context, key string) (*app.App, error) {
	f.queries++
	if key != secret {
		return nil, app.ErrNotFound
	}
	return f.a, nil
}
func (f *fixture) OriginAllowed(context.Context, uuid.UUID, string) (bool, error) {
	f.queries++
	return true, nil
}
func (f *fixture) LogoutHint(ctx context.Context, token string) (session.Identity, error) {
	switch token {
	case "old":
		return session.Identity{AppID: f.a.ID()}, nil
	case "forged":
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	return f.Hint(ctx, token, 0)
}
func (f *fixture) Hint(_ context.Context, hint string, grace time.Duration) (session.Identity, error) {
	who := session.Identity{AppID: f.a.ID(), UserID: f.ss.UserID(), SessionID: f.ss.ID()}
	switch hint {
	case "wrong-app":
		who.AppID = uuid.NewV7()
	case "other":
		who.UserID = uuid.NewV7()
	case "old":
		if grace < time.Hour {
			return session.Identity{}, session.ErrInvalidAccessToken
		}
	}
	return who, nil
}
func (f *fixture) SignOn(context.Context, *app.App, string) (*session.Session, error) {
	if f.signedOut {
		return nil, session.ErrInvalidToken
	}
	return f.ss, nil
}
func (f *fixture) FindSignOn(ctx context.Context, a *app.App, key string) (*session.Session, error) {
	return f.SignOn(ctx, a, key)
}
func (f *fixture) SignOut(context.Context, *app.App, string) error       { f.signOuts++; return nil }
func (f *fixture) SignOutOf(context.Context, uuid.UUID, uuid.UUID) error { f.revoked++; return nil }
func (f *fixture) Authorize(context.Context, *session.Session, sessions.Authorization) (string, error) {
	return "grant", nil
}

func (f *fixture) Login(context.Context, sessions.Credentials) (sessions.Tokens, error) {
	return sessions.Tokens{}, f.signInError
}

func post(target string, q url.Values) *http.Request {
	r := httptest.NewRequest(http.MethodPost, target, strings.NewReader(q.Encode()))
	r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return r
}

func TestCaller(t *testing.T) {
	for _, tc := range []struct {
		name, key            string
		basic, browser, deny bool
		status, queries      int
	}{
		{"basic", secret, true, false, false, 200, 2},
		{"form", secret, false, false, false, 200, 2},
		{"public", "", false, true, false, 200, 2},
		{"wrong", "wrong", true, false, false, 401, 2},
		{"browser basic", secret, true, true, false, 400, 0},
		{"browser form", secret, false, true, false, 400, 0},
		{"cached backend", "known", true, false, true, 200, 0},
		{"limit secret", secret, true, false, true, 429, 0},
		{"limit public", "", false, true, true, 429, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, f := setup(t)
			f.deny = tc.deny
			id := f.a.ID().String()
			q := url.Values{}
			if !tc.basic {
				q.Set("client_id", id)
				q.Set("client_secret", tc.key)
			}
			r := post("/", q)
			if tc.basic {
				r.SetBasicAuth(url.QueryEscape(id), url.QueryEscape(tc.key))
			}
			if tc.browser {
				r.Header.Set("Origin", "https://shop.test")
			}
			w := httptest.NewRecorder()
			_, from, ok := p.caller(w, r.WithContext(rpc.WithRequest(r, p.Messages)))
			if ok != (tc.status == 200) || w.Code != tc.status || f.queries != tc.queries || ok && (from.app != f.a || from.authenticated != (tc.key != "")) {
				t.Fatalf("ok=%v status=%d lookups=%d", ok, w.Code, f.queries)
			}
		})
	}
}

func (f *fixture) UserOf(_ context.Context, _ string, check func(uuid.UUID) error) (*user.User, uuid.UUID, error) {
	return nil, uuid.UUID{}, check(uuid.UUID{})
}
func TestLimitBeforeOIDCOriginChecks(t *testing.T) {
	p, f := setup(t)
	f.deny = true
	for i, serve := range []http.HandlerFunc{p.preflight, p.userInfo} {
		r := httptest.NewRequest([]string{"OPTIONS", "GET"}[i], "/", nil)
		r.Header.Set("Origin", "https://shop.test")
		w := httptest.NewRecorder()
		p.withClient(serve).ServeHTTP(w, r)
		if w.Code != []int{204, 429}[i] || f.queries != 1 {
			t.Fatalf("status=%d lookups=%d", w.Code, f.queries)
		}
	}
}

func TestAuthorize(t *testing.T) {
	for _, tc := range []struct{ name, key, value, problem string }{
		{"unregistered redirect", "redirect_uri", "https://other.test/cb", "local"},
		{"silent without session", "", "", "login_required"},
		{"conflicting prompt", "prompt", "none login", "invalid_request"},
		{"negative age", "max_age", "-1", "invalid_request"},
		{"too old", "max_age", "5", "login_required"},
		{"recent", "max_age", "120", ""},
		{"audience", "id_token_hint", "wrong-app", "invalid_request"},
		{"subject", "id_token_hint", "other", "login_required"},
		{"matching hint", "id_token_hint", "valid", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, f := setup(t)
			q := url.Values{"client_id": {f.a.ID().String()}, "redirect_uri": {redirect}, "response_type": {"code"}, "code_challenge_method": {"S256"}, "code_challenge": {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"}, "prompt": {"none"}}
			if tc.key != "" {
				q.Set(tc.key, tc.value)
			} else {
				f.signedOut = true
			}
			w := httptest.NewRecorder()
			p.authorize(w, httptest.NewRequest("GET", "/?"+q.Encode(), nil))
			location := w.Header().Get("Location")
			if tc.problem == "local" {
				if w.Code != 400 || location != "" {
					t.Fatalf("unsafe redirect %d %q", w.Code, location)
				}
				return
			}
			u, err := url.Parse(location)
			if err != nil || w.Code != 303 || !strings.HasPrefix(location, redirect+"?") || u.Query().Get("error") != tc.problem || (u.Query().Get("code") == "grant") != (tc.problem == "") {
				t.Fatalf("status=%d location=%q", w.Code, location)
			}
		})
	}
}

func (f *fixture) Begin(_ context.Context, start federation.Start) (string, string, error) {
	f.started = append(f.started, start)
	return "https://id.test/authorize", "flow", nil
}

func TestAuthorizeProviderHint(t *testing.T) {
	for _, tc := range []struct {
		name, provider, extra string
		signedOut             bool
		leaves                bool
	}{
		{"signed out", "oidc", "", true, true},
		{"unknown provider", "github", "", true, false},
		{"connecting", "oidc", "link", true, false},
		{"signed on", "oidc", "", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, f := setup(t)
			f.signedOut = tc.signedOut
			q := url.Values{"client_id": {f.a.ID().String()}, "redirect_uri": {redirect}, "response_type": {"code"}, "code_challenge_method": {"S256"}, "code_challenge": {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"}, "provider": {tc.provider}}
			if tc.extra == "link" {
				q.Set("link", "oidc")
			}
			w := httptest.NewRecorder()
			p.authorize(w, httptest.NewRequest("GET", "/?"+q.Encode(), nil))
			location := w.Header().Get("Location")
			if tc.leaves {
				if w.Code != 303 || location != "https://id.test/authorize" || len(f.started) != 1 {
					t.Fatalf("status=%d location=%q started=%d", w.Code, location, len(f.started))
				}
				// The request that the provider's answer resumes names no provider, so it cannot loop.
				back, _ := url.ParseQuery(f.started[0].Query)
				if f.started[0].Provider != "oidc" || back.Has("provider") || back.Get("client_id") != f.a.ID().String() {
					t.Fatalf("start=%+v", f.started[0])
				}
				return
			}
			if len(f.started) != 0 || w.Code != 303 {
				t.Fatalf("status=%d started=%d", w.Code, len(f.started))
			}
			if tc.signedOut && (!strings.HasPrefix(location, "https://auth.test/oauth2/login?") || strings.Contains(location, "provider=")) {
				t.Fatalf("login page %q", location)
			}
		})
	}
}

func TestLogoutConfirmation(t *testing.T) {
	for _, tc := range []struct {
		name, hint, origin        string
		status, revoked, signOuts int
	}{
		{"ask", "", "", 200, 0, 0},
		{"matching", "valid", "", 303, 1, 1},
		{"different user", "other", "", 200, 1, 0},
		{"different audience", "wrong-app", "", 400, 0, 0},
		{"expired", "old", "", 200, 0, 0},
		{"forged", "forged", "", 400, 0, 0},
		{"cross site", "", "https://other.test", 403, 0, 0},
		{"confirmed", "", "https://auth.test", 303, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, f := setup(t)
			target := "/?" + url.Values{"client_id": {f.a.ID().String()}, "post_logout_redirect_uri": {redirect}, "id_token_hint": {tc.hint}}.Encode()
			r := httptest.NewRequest("GET", target, nil)
			if tc.origin != "" {
				r = post(target, url.Values{"action": {"logout"}})
				r.Header.Set("Origin", tc.origin)
			}
			w := httptest.NewRecorder()
			p.logout(w, r)
			if w.Code != tc.status || f.revoked != tc.revoked || f.signOuts != tc.signOuts {
				t.Fatalf("status=%d sessions=%d sign-outs=%d", w.Code, f.revoked, f.signOuts)
			}
		})
	}
}

func (f *fixture) Return(context.Context, string) (*identity.Flow, error) {
	f.returned++
	return nil, identity.ErrNoFlow
}
func (f *fixture) Held(_ context.Context, token string) (*identity.Flow, error) {
	if token != "waiting" || f.released != 0 {
		return nil, identity.ErrNoFlow
	}
	return &identity.Flow{Provider: "oidc", External: &identity.External{Issuer: "https://id.test"}}, nil
}
func (f *fixture) Release(ctx context.Context, token string) (*identity.Flow, error) {
	flow, err := f.Held(ctx, token)
	if err == nil {
		f.released++
	}
	return flow, err
}
func (f *fixture) LinkIdentity(context.Context, uuid.UUID, uuid.UUID, identity.External) error {
	f.linked++
	return nil
}
func (f *fixture) Handle(context.Context, uuid.UUID) (string, error) { return "Ada", nil }

func TestLinkCookies(t *testing.T) {
	p, f := setup(t)
	for _, cookie := range []string{"", "wrong", "state"} {
		r := httptest.NewRequest("GET", "/?state=state", nil)
		if cookie != "" {
			r.AddCookie(p.named(flowCookie("state"), cookie, 60))
		}
		w := httptest.NewRecorder()
		p.callback(w, r)
		if w.Code != 400 || (f.returned == 1) != (cookie == "state") || (w.Header().Get("Set-Cookie") != "") != (cookie == "state") {
			t.Fatalf("flow cookie %q: returned=%d", cookie, f.returned)
		}
	}
	user := f.ss.UserID().String()
	for _, tc := range []struct {
		token, id, shown string
		yes              bool
		released, linked int
	}{
		{"", user, "waiting", true, 0, 0},
		{"waiting", user, "swapped", true, 0, 0},
		{"waiting", "swapped", "waiting", true, 0, 0},
		{"waiting", user, "waiting", false, 1, 0},
		{"waiting", user, "waiting", true, 1, 1},
	} {
		f.released, f.linked = 0, 0
		r := post("/", nil)
		if tc.token != "" {
			r.AddCookie(p.named(linkCookie(f.a), tc.token, 60))
		}
		w := httptest.NewRecorder()
		answer := func() { p.answerHeld(w, r, &request{app: f.a, query: url.Values{}}, tc.yes, tc.id, mark(tc.shown)) }
		answer()
		if (w.Header().Get("Set-Cookie") != "") != (tc.released == 1) {
			t.Fatalf("cookie not handled for %+v", tc)
		}
		answer()
		if f.released != tc.released || f.linked != tc.linked {
			t.Fatalf("%+v: released=%d linked=%d", tc, f.released, f.linked)
		}
	}
}

type subjectLimit map[string]int

func (l subjectLimit) Allow(k string) bool { l[k]++; return l[k] <= 30 }

type signedUsers struct {
	SignIns
	verifier *jwt.Verifier
}

func (s signedUsers) UserOf(ctx context.Context, token string, check func(uuid.UUID) error) (*user.User, uuid.UUID, error) {
	who, err := s.verifier.Verify(ctx, token)
	if denied := check(who.UserID); denied != nil {
		return nil, uuid.UUID{}, denied
	}
	if err != nil {
		return nil, uuid.UUID{}, err
	}
	return user.Restore(who.UserID, who.AppID, nil, "", "", user.Active, time.Now()), who.AppID, nil
}

// signedIn answers every access token with u, a user of the app.
type signedIn struct {
	SignIns
	u     *user.User
	appID uuid.UUID
}

func (s signedIn) UserOf(context.Context, string, func(uuid.UUID) error) (*user.User, uuid.UUID, error) {
	return s.u, s.appID, nil
}

// The picture claim is a URL or not there: one of a key is made by the app's
// picture URL.
func TestUserInfoPicture(t *testing.T) {
	p, f := setup(t)
	u := user.Restore(uuid.NewV7(), f.a.PoolID(), nil, "Ada", "", user.Active, time.Now())
	ask := func(appID uuid.UUID) (int, map[string]any) {
		p.SignIns = signedIn{f, u, appID}
		w := httptest.NewRecorder()
		p.withClient(p.userInfo).ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
		var claims map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &claims); err != nil {
			t.Fatal(err)
		}
		return w.Code, claims
	}
	for _, tc := range []struct {
		pictureURL string
		picture    user.Picture
		want       any
	}{
		{"", "", nil},
		{"", "ada.png", nil},
		{"", "https://photos.example.test/ada", "https://photos.example.test/ada"},
		{"https://cdn.example.test/{key}", "", nil},
		{"https://cdn.example.test/{key}", "ada.png", "https://cdn.example.test/ada.png"},
		{"https://cdn.example.test/{key}", "https://photos.example.test/ada", "https://photos.example.test/ada"},
	} {
		if err := f.a.SetPictureURL(tc.pictureURL); err != nil {
			t.Fatal(err)
		}
		u.SetPicture(tc.picture)
		status, claims := ask(f.a.ID())
		if got, held := claims["picture"]; status != http.StatusOK || got != tc.want || held != (tc.want != nil) || claims["name"] != "Ada" {
			t.Errorf("%+v: %d %v", tc, status, claims)
		}
	}
	if status, claims := ask(uuid.NewV7()); status != http.StatusInternalServerError || claims["name"] != nil {
		t.Fatalf("an app that cannot be read: %d %v", status, claims)
	}
}

func TestUserInfoLimitsVerifiedSubjects(t *testing.T) {
	p, f := setup(t)
	p.Clients = subjectLimit{}
	key, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	keys := jwt.Keys{Access: ring, ID: ring}
	clk := clock.Fixed(time.Now())
	issuer, err := jwt.NewIssuer(p.issuer, keys, time.Hour, clk)
	if err != nil {
		t.Fatal(err)
	}
	p.SignIns = signedUsers{f, jwt.NewVerifier(p.issuer, keys, clk)}
	request := func(token string, want int) {
		t.Helper()
		r := httptest.NewRequest("GET", "/", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		p.withClient(p.userInfo).ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("got %d want %d", w.Code, want)
		}
	}
	for range 100 {
		token, _, err := issuer.Issue(t.Context(), sessions.AccessToken{UserID: uuid.NewV7(), AppID: f.a.ID(), SessionID: uuid.NewV7()})
		if err != nil {
			t.Fatal(err)
		}
		request(token, 200)
	}
	for range 30 {
		request("bad.jwt.token", 401)
	}
	request("bad.jwt.token", 429)
}
