package oidc

import (
	"context"
	"encoding/json"
	"html"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/access"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/oauth"
	"github.com/luminyra/ward/internal/domain/org"
	"github.com/luminyra/ward/internal/domain/session"
)

const (
	deck     = "https://deck.test/mcp"
	loopback = "http://localhost:3118/callback"
	sneaky   = `<script>alert(1)</script>"Claude`
)

// registrations has one client.
type registrations struct {
	c    *oauth.Client
	used int
}

func (r *registrations) Register(_ context.Context, name string, uris []string) (*oauth.Client, error) {
	return oauth.NewClient(name, uris, time.Unix(1, 0))
}
func (r *registrations) Find(_ context.Context, id string) (*oauth.Client, error) {
	if id != r.c.PublicID() {
		return nil, oauth.ErrUnknownClient
	}
	return r.c, nil
}
func (r *registrations) AllowsRedirect(c *oauth.Client, uri string) bool {
	return app.RedirectIn(c.RedirectURIs, uri)
}
func (r *registrations) Use(context.Context, uuid.UUID) error { r.used++; return nil }

// granting records what is authorized, and who is signed on.
type granting struct {
	*fixture
	asked []sessions.Authorization
	orgs  []org.Membership
}

func (g *granting) Of(context.Context, uuid.UUID, uuid.UUID) (access.Access, error) {
	return access.Access{Organizations: g.orgs}, nil
}

func (g *granting) Authorize(_ context.Context, _ *session.Session, a sessions.Authorization) (string, error) {
	if a.OrganizationID != (uuid.UUID{}) && !slices.ContainsFunc(g.orgs, func(m org.Membership) bool { return m.Organization.ID() == a.OrganizationID }) {
		return "", org.ErrNotMember
	}
	g.asked = append(g.asked, a)
	return "grant", nil
}

func registeredSetup(t *testing.T) (*Provider, *granting, *registrations) {
	t.Helper()
	p, f := setup(t)
	g := &granting{fixture: f}
	c, err := oauth.NewClient(sneaky, []string{loopback}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	r := &registrations{c: c}
	p.Memberships = g
	p.SignIns, p.Registrations, p.Resources = g, r, oauth.Resources{deck: f.a.ID(), "https://gone.test/mcp": uuid.New()}
	return p, g, r
}

func asks(r *registrations, extra ...string) url.Values {
	q := url.Values{
		"client_id": {r.c.PublicID()}, "redirect_uri": {loopback}, "response_type": {"code"}, "state": {"s"}, "resource": {deck},
		"code_challenge_method": {"S256"}, "code_challenge": {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"},
		"scope": {"openid email offline_access"}, "prompt": {"consent"},
	}
	for i := 0; i < len(extra); i += 2 {
		if extra[i+1] == "" {
			q.Del(extra[i])
		} else {
			q.Set(extra[i], extra[i+1])
		}
	}
	return q
}

func TestRegisteredAuthorizeRefuses(t *testing.T) {
	for _, tc := range []struct{ name, key, value, problem string }{
		{"another redirect", "redirect_uri", "http://localhost:3118/other", "local"},
		{"another site", "redirect_uri", "https://evil.test/callback", "local"},
		{"another loopback name", "redirect_uri", "http://127.0.0.1:3118/callback", "local"},
		{"an unknown client", "client_id", oauth.ClientPrefix + uuid.New().String(), "local"},
		{"no resource", "resource", "", "invalid_target"},
		{"an unknown resource", "resource", deck + "/ward", "invalid_target"},
		{"a malformed resource", "resource", "deck", "invalid_target"},
		{"an app that is gone", "resource", "https://gone.test/mcp", "invalid_target"},
		{"no challenge", "code_challenge", "", "invalid_request"},
		{"a plain challenge", "code_challenge_method", "plain", "invalid_request"},
		{"a token", "response_type", "token", "unsupported_response_type"},
		{"without asking", "prompt", "none", "consent_required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, g, r := registeredSetup(t)
			w := do(p, httptest.NewRequest("GET", p.issuer+authorizePath+"?"+asks(r, tc.key, tc.value).Encode(), nil))
			location := w.Header().Get("Location")
			if tc.problem == "local" {
				if w.Code != 400 || location != "" || !strings.Contains(w.Body.String(), "This program is not registered here") {
					t.Fatalf("status=%d location=%q", w.Code, location)
				}
				return
			}
			to, err := url.Parse(location)
			if err != nil || w.Code != 303 || !strings.HasPrefix(location, loopback+"?") || to.Query().Get("error") != tc.problem ||
				to.Query().Get("state") != "s" || to.Query().Get("iss") != p.Issuer || len(g.asked) != 0 {
				t.Fatalf("status=%d location=%q", w.Code, location)
			}
		})
	}
	p, _, r := registeredSetup(t)
	if w := do(p, httptest.NewRequest("GET", p.issuer+authorizePath+"?"+asks(r).Encode()+"&resource=https%3A%2F%2Fother.test", nil)); w.Code != 400 {
		t.Errorf("two resources: %d", w.Code)
	}
}

var (
	action = regexp.MustCompile(`<form method="post" action="([^"]+)" id="main">`)
	state  = regexp.MustCompile(`name="page" value="([^"]+)"`)
)

func TestConsentPage(t *testing.T) {
	p, g, r := registeredSetup(t)
	// Signed on already, the browser is asked all the same, and again.
	var page string
	for range 2 {
		w := do(p, httptest.NewRequest("GET", p.issuer+authorizePath+"?"+asks(r, "redirect_uri", "http://localhost:50123/callback").Encode(), nil))
		page = w.Body.String()
		if w.Code != 200 || len(g.asked) != 0 {
			t.Fatalf("status=%d codes=%d", w.Code, len(g.asked))
		}
		if policy := w.Header().Get("Content-Security-Policy"); !strings.Contains(policy, "frame-ancestors 'none'") || w.Header().Get("X-Frame-Options") != "DENY" ||
			w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("headers %v", w.Header())
		}
	}
	for _, want := range []string{html.EscapeString("<script>alert(1)</script>"), "not verified", "localhost:50123", "shop", "Ada", "on this computer", "Use another account"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not say %q", want)
		}
	}
	if strings.Contains(page, "<script>alert") {
		t.Error("the name is not escaped")
	}
	// Another language is the same question.
	found := state.FindStringSubmatch(page)
	if found == nil {
		t.Fatal("no state")
	}
	again := post(p.issuer+lookPath, url.Values{"page": {html.UnescapeString(found[1])}, "language": {"zh-CN"}})
	again.Header.Set("Origin", p.origin)
	if w := do(p, again); w.Code != 200 || !strings.Contains(w.Body.String(), "名称由对方自称") || !strings.Contains(w.Body.String(), "localhost:50123") || strings.Contains(w.Body.String(), "<script>alert") {
		t.Errorf("in Chinese: %d", w.Code)
	}

	target := html.UnescapeString(action.FindStringSubmatch(page)[1])
	user := g.ss.UserID().String()
	for _, tc := range []struct {
		name, action, user, origin string
		status, codes              int
		location                   string
	}{
		{"another site", "allow", user, "https://evil.test", 403, 0, ""},
		{"no origin", "allow", user, "", 403, 0, ""},
		{"a sandboxed page", "allow", user, "null", 403, 0, ""},
		{"no answer", "", user, p.origin, 400, 0, ""},
		{"another account", "allow", uuid.New().String(), p.origin, 303, 0, p.issuer + authorizePath},
		{"no account", "allow", "", p.origin, 303, 0, p.issuer + authorizePath},
		{"refused", "refuse", user, p.origin, 303, 0, "http://localhost:50123/callback?error=access_denied"},
		{"allowed", "allow", user, p.origin, 303, 1, "http://localhost:50123/callback?code=grant"},
	} {
		g.asked = nil
		req := post(target, url.Values{"action": {tc.action}, "user": {tc.user}})
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		w := do(p, req)
		if w.Code != tc.status || len(g.asked) != tc.codes || !strings.HasPrefix(w.Header().Get("Location"), tc.location) || tc.location == "" && w.Header().Get("Location") != "" {
			t.Errorf("%s: %d %q, %d codes", tc.name, w.Code, w.Header().Get("Location"), len(g.asked))
		}
	}
	if a := g.asked[0]; a.ClientID != r.c.ID || a.Resource != deck || a.AppID != g.a.ID() || a.RedirectURI != "http://localhost:50123/callback" ||
		!slices.Equal(a.Scopes, []string{oauth.ScopeEmail, oauth.ScopeOfflineAccess}) || r.used != 1 {
		t.Errorf("asked %+v, used %d", a, r.used)
	}

	// Signed out meanwhile, or never signed in, the login page comes first.
	g.signedOut = true
	late := post(target, url.Values{"action": {"allow"}, "user": {user}})
	late.Header.Set("Origin", p.origin)
	if w := do(p, late); w.Code != 303 || !strings.HasPrefix(w.Header().Get("Location"), p.issuer+authorizePath+"?") {
		t.Errorf("signed out: %d %q", w.Code, w.Header().Get("Location"))
	}
	w := do(p, httptest.NewRequest("GET", p.issuer+authorizePath+"?"+asks(r, "link", "oidc", "provider", "oidc", "id_token_hint", "other").Encode(), nil))
	to, err := url.Parse(w.Header().Get("Location"))
	if err != nil || to.Path != loginPath || to.Query().Get("resource") != deck || to.Query().Has("link") || to.Query().Has("provider") || to.Query().Has("id_token_hint") {
		t.Errorf("to sign in: %q", to)
	}
	// An app's own request is no registered client's to consent to.
	q := asks(r, "client_id", g.a.ID().String(), "redirect_uri", redirect)
	own := post(p.issuer+consentPath+"?"+q.Encode(), url.Values{"action": {"allow"}, "user": {user}})
	own.Header.Set("Origin", p.origin)
	if w := do(p, own); w.Code != 400 {
		t.Errorf("an app's: %d", w.Code)
	}
}

// A user in organizations picks which one the client works for.
func TestConsentToAnOrganization(t *testing.T) {
	p, g, r := registeredSetup(t)
	member := func(name string) org.Membership {
		o, err := org.New(uuid.NewV7(), g.a.PoolID(), name, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return org.Membership{Organization: o}
	}
	ask := func() string {
		return do(p, httptest.NewRequest("GET", p.issuer+authorizePath+"?"+asks(r).Encode(), nil)).Body.String()
	}
	if strings.Contains(ask(), "<select") {
		t.Error("asked for an organization without any")
	}
	acme, globex := member("Acme <b>"), member("Globex")
	option := func(m org.Membership, selected string) string {
		return `<option value="` + m.Organization.ID().String() + `" ` + selected + `>` + html.EscapeString(m.Organization.Name()) + `</option>`
	}
	// The only one is what Deck would take, too.
	g.orgs = []org.Membership{acme}
	if page := ask(); !strings.Contains(page, option(acme, "selected")) || !strings.Contains(page, `<option value="">None`) {
		t.Errorf("one organization: %s", page)
	}
	g.orgs = []org.Membership{acme, globex}
	page := ask()
	if !strings.Contains(page, option(acme, "")) || !strings.Contains(page, option(globex, "")) {
		t.Errorf("two: %s", page)
	}
	// What was picked stays when the page changes its language.
	again := post(p.issuer+lookPath, url.Values{"page": {html.UnescapeString(state.FindStringSubmatch(page)[1])}, "language": {"zh-CN"}, "organization": {globex.Organization.ID().String()}})
	again.Header.Set("Origin", p.origin)
	if chinese := do(p, again).Body.String(); !strings.Contains(chinese, option(globex, "selected")) || !strings.Contains(chinese, option(acme, "")) {
		t.Errorf("in Chinese: %s", chinese)
	}

	target := html.UnescapeString(action.FindStringSubmatch(page)[1])
	for _, tc := range []struct {
		name, picked string
		status       int
		location     string
		want         uuid.UUID
	}{
		{"one of theirs", globex.Organization.ID().String(), 303, loopback + "?code=grant", globex.Organization.ID()},
		{"none", "", 303, loopback + "?code=grant", uuid.UUID{}},
		{"one they are not in", uuid.New().String(), 303, p.issuer + authorizePath, uuid.UUID{}},
		{"no ID", "acme", 400, "", uuid.UUID{}},
	} {
		g.asked = nil
		req := post(target, url.Values{"action": {"allow"}, "user": {g.ss.UserID().String()}, "organization": {tc.picked}})
		req.Header.Set("Origin", p.origin)
		w := do(p, req)
		granted := strings.Contains(tc.location, "code=")
		if w.Code != tc.status || !strings.HasPrefix(w.Header().Get("Location"), tc.location) || (len(g.asked) == 1) != granted || granted && g.asked[0].OrganizationID != tc.want {
			t.Errorf("%s: %d %q, asked %+v", tc.name, w.Code, w.Header().Get("Location"), g.asked)
		}
	}
}

func TestRegister(t *testing.T) {
	p, _, _ := registeredSetup(t)
	send := func(media, body string) (*httptest.ResponseRecorder, map[string]any) {
		r := httptest.NewRequest("POST", p.issuer+registerPath, strings.NewReader(body))
		r.Header.Set("Content-Type", media)
		w := do(p, r)
		var answer map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &answer); err != nil {
			t.Fatal(err)
		}
		return w, answer
	}
	w, made := send("application/json; charset=utf-8", `{"client_name":"Claude Code (deck)","redirect_uris":["`+loopback+`"],"grant_types":["authorization_code","refresh_token"],
		"response_types":["code"],"token_endpoint_auth_method":"client_secret_post","application_type":"native","scope":"offline_access","unknown":{"a":1}}`)
	if w.Code != http.StatusCreated || made["client_name"] != "Claude Code (deck)" || made["token_endpoint_auth_method"] != "none" || made["client_secret"] != nil ||
		made["client_id_issued_at"] != 1.0 || !strings.HasPrefix(made["client_id"].(string), oauth.ClientPrefix) || w.Header().Get("Cache-Control") != "no-store" ||
		!slices.Equal(made["redirect_uris"].([]any), []any{loopback}) {
		t.Fatalf("status=%d %v", w.Code, made)
	}
	for _, tc := range []struct{ name, media, body, problem string }{
		{"a form", "application/x-www-form-urlencoded", "redirect_uris=" + loopback, "invalid_client_metadata"},
		{"plain text", "text/plain", `{"redirect_uris":["` + loopback + `"]}`, "invalid_client_metadata"},
		{"no JSON", "application/json", `{`, "invalid_client_metadata"},
		{"one URI", "application/json", `{"redirect_uris":"` + loopback + `"}`, "invalid_client_metadata"},
		{"no redirect", "application/json", `{"client_name":"x"}`, "invalid_redirect_uri"},
		{"another grant", "application/json", `{"redirect_uris":["` + loopback + `"],"grant_types":["client_credentials"]}`, "invalid_client_metadata"},
		{"another response", "application/json", `{"redirect_uris":["` + loopback + `"],"response_types":["token"]}`, "invalid_client_metadata"},
		{"too much", "application/json", `{"redirect_uris":["` + loopback + `"],"client_name":"` + strings.Repeat("x", maxForm) + `"}`, "invalid_client_metadata"},
	} {
		if w, answer := send(tc.media, tc.body); w.Code != 400 || answer["error"] != tc.problem {
			t.Errorf("%s: %d %v", tc.name, w.Code, answer)
		}
	}
}

// Without resources there is no trace of any of it.
func TestRegisteredOff(t *testing.T) {
	p, _, r := registeredSetup(t)
	discovery := func() map[string]any {
		var doc map[string]any
		if err := json.Unmarshal(do(p, httptest.NewRequest("GET", p.issuer+discoveryPath, nil)).Body.Bytes(), &doc); err != nil {
			t.Fatal(err)
		}
		return doc
	}
	if got := discovery()["registration_endpoint"]; got != p.issuer+registerPath {
		t.Errorf("registration_endpoint %v", got)
	}
	p.Resources = nil
	if doc := discovery(); doc["registration_endpoint"] != nil {
		t.Error("off, the metadata names the endpoint")
	}
	for _, pattern := range []string{"POST " + registerPath, "POST " + consentPath, "GET " + metadataPath} {
		if p.Handlers()[pattern] != nil {
			t.Errorf("off, %s is served", pattern)
		}
	}
	if w := do(p, httptest.NewRequest("GET", p.issuer+authorizePath+"?"+asks(r).Encode(), nil)); w.Code != 400 || w.Header().Get("Location") != "" {
		t.Errorf("off, authorize: %d", w.Code)
	}
}

func TestMetadataPaths(t *testing.T) {
	for issuer, want := range map[string][]string{
		"https://auth.test":       {metadataPath},
		"https://auth.test/":      {metadataPath},
		"https://auth.test/ward/": {metadataPath, metadataPath + "/ward"},
	} {
		p, _, _ := registeredSetup(t)
		p.issuer = strings.TrimSuffix(issuer, "/")
		if got := p.metadataPaths(); !slices.Equal(got, want) {
			t.Errorf("%s: %v", issuer, got)
		}
	}
}
