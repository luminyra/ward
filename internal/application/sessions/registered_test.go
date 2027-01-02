package sessions_test

import (
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/oauth"
	"github.com/luminyra/ward/internal/domain/org"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

const deck = "https://deck.test/mcp"

var claude = &oauth.Client{ID: uuid.New(), Name: "Claude Code (deck)"}

// registeredSetup has registered clients sign in to appID for deck.
func registeredSetup(t *testing.T) (signingOn, *session.Session, string) {
	t.Helper()
	s := signOnSetup(t)
	s.service.Resources = oauth.Resources{deck: appID}
	signOn, token := s.signOn(t)
	return s, signOn, token
}

// allowed is the exchange of a code that ada allowed the client.
func (s signingOn) allowed(t *testing.T, signOn *session.Session, c *oauth.Client) sessions.CodeExchange {
	t.Helper()
	code, err := s.service.Authorize(t.Context(), signOn, sessions.Authorization{
		AppID: appID, RedirectURI: callback, Challenge: codeChallenge, Scopes: []string{oauth.ScopeOfflineAccess}, ClientID: c.ID, Resource: deck,
	})
	if err != nil {
		t.Fatal(err)
	}
	return sessions.CodeExchange{Code: code, RedirectURI: callback, Verifier: codeVerifier, Client: c, Resource: deck}
}

func (s signingOn) session(refreshToken string) *session.Session {
	return s.sessions.byToken[seal.HashOpaqueToken(refreshToken)]
}

// A registered client gets a session of its own, which outlives the browser's
// and ends without it.
func TestRegisteredClientSession(t *testing.T) {
	s, signOn, token := registeredSetup(t)
	ctx := t.Context()
	browser, err := s.service.Exchange(ctx, s.code(t, signOn, appID))
	if err != nil {
		t.Fatal(err)
	}
	atClient := activity.WithClient(ctx, activity.Client{IP: "203.0.113.7", UserAgent: "claude-code/2"})
	granted, err := s.service.Exchange(atClient, s.allowed(t, signOn, claude))
	if err != nil {
		t.Fatal(err)
	}
	its := s.session(granted.RefreshToken)
	if granted.AccessToken == "" || granted.IDToken != "" || its.ClientID() != claude.ID || its.Resource() != deck || its.AppID() != appID ||
		its.UserID() != s.ada.ID() || its.Device() != (session.Device{Name: claude.Name}) || its.Client().UserAgent != "claude-code/2" ||
		its.SignOnID() != (uuid.UUID{}) || !its.AuthenticatedAt().Equal(signOn.CreatedAt()) {
		t.Fatalf("got %+v, %+v", granted, its)
	}
	if got := s.history.kinds(); !slices.Equal(got, []activity.Kind{activity.SignedIn, activity.SignedIn}) {
		t.Errorf("recorded %v", got)
	}

	// Signing the browser out ends its own session alone.
	if err := s.service.SignOut(ctx, shopApp(t), token); err != nil {
		t.Fatal(err)
	}
	if s.session(browser.RefreshToken).Open(now) || !its.Open(now) {
		t.Fatal("signing the browser out")
	}
	again, err := s.service.Refresh(ctx, uuid.UUID{}, granted.RefreshToken, sessions.ByClient(claude.ID, ""))
	if err != nil || again.AccessToken == "" {
		t.Fatalf("refresh: %v", err)
	}
	// Each can be ended by itself, and all of them together.
	if err := s.service.Revoke(ctx, session.Identity{UserID: s.ada.ID()}, its.ID()); err != nil || its.Open(now) {
		t.Fatalf("revoke: %v", err)
	}
	if _, err := s.service.Refresh(ctx, uuid.UUID{}, again.RefreshToken, sessions.ByClient(claude.ID, deck)); !errors.Is(err, session.ErrInvalidToken) {
		t.Errorf("after revoking: %v", err)
	}
}

// Neither a code nor a refresh token works for anyone else, whose try leaves
// it good for its owner.
func TestRegisteredClientOwnsItsGrants(t *testing.T) {
	s, signOn, _ := registeredSetup(t)
	ctx := t.Context()
	other := &oauth.Client{ID: uuid.New(), Name: "Other"}

	code := s.allowed(t, signOn, claude)
	for name, tc := range map[string]struct {
		change func(*sessions.CodeExchange)
		want   error
	}{
		"another client":       {func(c *sessions.CodeExchange) { c.Client = other }, oauth.ErrInvalidGrant},
		"the app":              {func(c *sessions.CodeExchange) { c.Client, c.AppID = nil, appID }, oauth.ErrInvalidGrant},
		"another resource":     {func(c *sessions.CodeExchange) { c.Resource = deck + "/ward" }, oauth.ErrInvalidTarget},
		"another redirect URI": {func(c *sessions.CodeExchange) { c.RedirectURI = callback + "x" }, oauth.ErrInvalidGrant},
		"another verifier":     {func(c *sessions.CodeExchange) { c.Verifier = codeVerifier + "x" }, oauth.ErrInvalidGrant},
	} {
		c := code
		tc.change(&c)
		if _, err := s.service.Exchange(ctx, c); !errors.Is(err, tc.want) {
			t.Errorf("the code, %s: %v", name, err)
		}
	}
	apps := s.code(t, signOn, appID)
	apps.AppID, apps.Client = uuid.UUID{}, claude
	if _, err := s.service.Exchange(ctx, apps); !errors.Is(err, oauth.ErrInvalidGrant) {
		t.Errorf("an app's code: %v", err)
	}
	granted, err := s.service.Exchange(ctx, code)
	if err != nil {
		t.Fatal(err)
	}

	refuses := func(name, token string) {
		t.Helper()
		for who, try := range map[string]func() error{
			"another client": func() error {
				_, err := s.service.Refresh(ctx, uuid.UUID{}, token, sessions.ByClient(other.ID, deck))
				return err
			},
			"the app":               func() error { _, err := s.service.Refresh(ctx, appID, token); return err },
			"the app, with its key": func() error { _, err := s.service.Refresh(ctx, appID, token, sessions.Authenticated()); return err },
			"no one":                func() error { _, err := s.service.Refresh(ctx, uuid.UUID{}, token); return err },
		} {
			if err := try(); !errors.Is(err, session.ErrInvalidToken) {
				t.Errorf("%s, %s: %v", name, who, err)
			}
		}
		for _, signOut := range []func() error{
			func() error { return s.service.Logout(ctx, appID, token) },
			func() error { return s.service.Logout(ctx, uuid.UUID{}, token) },
			func() error { return s.service.LogoutClient(ctx, other.ID, token) },
			func() error { return s.service.LogoutClient(ctx, uuid.UUID{}, token) },
		} {
			if err := signOut(); err != nil {
				t.Errorf("%s: %v", name, err)
			}
		}
		if !s.session(token).Open(s.service.Clock.Now()) {
			t.Fatalf("%s: someone else ended the session", name)
		}
	}
	refuses("current", granted.RefreshToken)
	if _, err := s.service.Refresh(ctx, uuid.UUID{}, granted.RefreshToken, sessions.ByClient(claude.ID, deck+"/ward")); !errors.Is(err, oauth.ErrInvalidTarget) {
		t.Errorf("another resource: %v", err)
	}
	next, err := s.service.Refresh(ctx, uuid.UUID{}, granted.RefreshToken, sessions.ByClient(claude.ID, deck))
	if err != nil {
		t.Fatal(err)
	}
	// Long replaced, a token is no news of a leak when it is not its owner's to
	// give; from its owner, it ends the session.
	s.service.Clock = clock.Fixed(now.Add(time.Hour))
	refuses("replaced", granted.RefreshToken)
	if _, err := s.service.Refresh(ctx, uuid.UUID{}, granted.RefreshToken, sessions.ByClient(claude.ID, deck)); !errors.Is(err, session.ErrInvalidToken) ||
		s.session(next.RefreshToken).EndReason() != session.TokenReused {
		t.Errorf("a replay: %v", err)
	}
	s.service.Clock = clock.Fixed(now)

	// An app's own refresh token is not a client's either.
	plain, err := s.service.Exchange(ctx, s.code(t, signOn, appID))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.service.Refresh(ctx, uuid.UUID{}, plain.RefreshToken, sessions.ByClient(claude.ID, deck)); !errors.Is(err, session.ErrInvalidToken) {
		t.Errorf("an app's token: %v", err)
	}
	if err := s.service.LogoutClient(ctx, claude.ID, plain.RefreshToken); err != nil || !s.session(plain.RefreshToken).Open(now) {
		t.Errorf("an app's session: %v", err)
	}

	// A code used twice ends what it was traded for.
	twice := s.allowed(t, signOn, claude)
	first, err := s.service.Exchange(ctx, twice)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.service.Exchange(ctx, twice); !errors.Is(err, oauth.ErrInvalidGrant) || s.session(first.RefreshToken).Open(now) {
		t.Errorf("a code used twice: %v", err)
	}
	// Its owner ends its own.
	last, err := s.service.Exchange(ctx, s.allowed(t, signOn, claude))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.service.LogoutClient(ctx, claude.ID, last.RefreshToken); err != nil || s.session(last.RefreshToken).EndReason() != session.Logout {
		t.Errorf("revoking: %v", err)
	}
}

// The session speaks for the organization that the user picked, if it is theirs.
func TestRegisteredClientOfAnOrganization(t *testing.T) {
	s, signOn, _ := registeredSetup(t)
	acme := uuid.New()
	asked := sessions.Authorization{AppID: appID, RedirectURI: callback, Challenge: codeChallenge, ClientID: claude.ID, Resource: deck, OrganizationID: acme}
	if _, err := s.service.Authorize(t.Context(), signOn, asked); !errors.Is(err, org.ErrNotMember) {
		t.Fatalf("somebody else's: %v", err)
	}
	s.grants.members[[2]uuid.UUID{acme, s.ada.ID()}] = []string{"credential_admin"}
	code, err := s.service.Authorize(t.Context(), signOn, asked)
	if err != nil {
		t.Fatal(err)
	}
	granted, err := s.service.Exchange(t.Context(), sessions.CodeExchange{Code: code, RedirectURI: callback, Verifier: codeVerifier, Client: claude})
	if err != nil || s.session(granted.RefreshToken).Organization() != acme || s.issued.OrgID != acme || !slices.Equal(s.issued.OrgRoles, []string{"credential_admin"}) {
		t.Fatalf("issued %+v, %v", s.issued, err)
	}
}

// What the configuration names no more, or for another app, grants nothing.
func TestRegisteredClientNeedsItsResource(t *testing.T) {
	for name, resources := range map[string]oauth.Resources{
		"none": nil, "another": {"https://other.test/mcp": appID}, "another app": {deck: sharedID},
	} {
		s, signOn, _ := registeredSetup(t)
		granted, err := s.service.Exchange(t.Context(), s.allowed(t, signOn, claude))
		if err != nil {
			t.Fatal(err)
		}
		late := s.allowed(t, signOn, claude)
		s.service.Resources = resources
		if _, err := s.service.Exchange(t.Context(), late); !errors.Is(err, oauth.ErrInvalidGrant) {
			t.Errorf("%s: a code: %v", name, err)
		}
		if _, err := s.service.Refresh(t.Context(), uuid.UUID{}, granted.RefreshToken, sessions.ByClient(claude.ID, deck)); !errors.Is(err, session.ErrInvalidToken) {
			t.Errorf("%s: a refresh token: %v", name, err)
		}
	}
}

// The login policy bounds the sessions of registered clients and the app's own
// apart, so that an AI and a browser do not sign each other out.
func TestLoginPolicyCountsRegisteredClientsApart(t *testing.T) {
	s, signOn, _ := registeredSetup(t)
	s.policy = session.LoginPolicy{MaxSessions: 1}
	exchange := func(c sessions.CodeExchange) *session.Session {
		t.Helper()
		granted, err := s.service.Exchange(t.Context(), c)
		if err != nil {
			t.Fatal(err)
		}
		return s.session(granted.RefreshToken)
	}
	browser := exchange(s.code(t, signOn, appID))
	first := exchange(s.allowed(t, signOn, claude))
	if !browser.Open(now) || !first.Open(now) {
		t.Fatal("a client signed the browser out")
	}
	second := exchange(s.allowed(t, signOn, claude))
	if first.EndReason() != session.SessionLimit || !second.Open(now) || !browser.Open(now) {
		t.Fatalf("the limit: first %q, second open %t, browser open %t", first.EndReason(), second.Open(now), browser.Open(now))
	}
	if exchange(s.code(t, signOn, appID)); browser.EndReason() != session.SessionLimit || !second.Open(now) {
		t.Fatal("a browser signed the client out, or not the other browser")
	}
}

// An account that may not sign in, or a browser signed out before the code was
// traded, gives a client nothing.
func TestRegisteredClientOfAnAccountThatIsShut(t *testing.T) {
	s, signOn, token := registeredSetup(t)
	granted, err := s.service.Exchange(t.Context(), s.allowed(t, signOn, claude))
	if err != nil {
		t.Fatal(err)
	}
	late := s.allowed(t, signOn, claude)
	if err := s.service.SignOut(t.Context(), shopApp(t), token); err != nil {
		t.Fatal(err)
	}
	if _, err := s.service.Exchange(t.Context(), late); !errors.Is(err, oauth.ErrInvalidGrant) {
		t.Errorf("after signing out: %v", err)
	}
	s.ada.Disable(user.Disabling{})
	if _, err := s.service.Refresh(t.Context(), uuid.UUID{}, granted.RefreshToken, sessions.ByClient(claude.ID, deck)); !errors.Is(err, session.ErrInvalidToken) ||
		s.session(granted.RefreshToken).EndReason() != session.UserDisabled {
		t.Errorf("a disabled account: %v", err)
	}
}
