//go:build integration

package e2e

import (
	"cmp"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/internal/application/bootstrap"
	"github.com/luminyra/ward/internal/port/rpc"
)

const (
	deckMCP    = "https://deck.example.test/mcp"
	webClient  = "https://claude.example.test/callback"
	mcpSetting = "[mcp]\nredirect_uris = [\"" + webClient + "\"]\n[[mcp.resources]]\nurl = \"" + deckMCP + "\"\n"
)

var consentForm = regexp.MustCompile(`action="([^"]+/oauth2/consent[^"]*)"[\s\S]*name="user" value="([^"]+)"`)

// registerClient registers a client as Claude Code does.
func registerClient(t *testing.T, h *harness, name, redirect string) oidcClient {
	t.Helper()
	r := h.c.do("POST", "/oauth2/register", nil, `{"client_name":"`+name+`","redirect_uris":["`+redirect+`"],
		"grant_types":["authorization_code","refresh_token"],"response_types":["code"],"token_endpoint_auth_method":"none"}`)
	id, _ := r.body["client_id"].(string)
	if r.status != http.StatusCreated || id == "" || r.body["client_secret"] != nil {
		t.Fatalf("register: %d %v", r.status, r.body)
	}
	return oidcClient{id: id, redirect: redirect, verifier: strings.Repeat("m", 50)}
}

// asksFor is an authorization request with what the SDK of MCP clients sends.
func (a oidcClient) asksFor(resource string, extra ...string) string {
	return a.authorize(append([]string{"resource", resource, "scope", "offline_access", "prompt", "consent", "nonce", ""}, extra...)...)
}

// answers gives the answer to the consent page r, and returns where the browser
// goes.
func (b *browser) answers(r pageResponse, answer string, header ...string) pageResponse {
	t := b.h.c.t
	t.Helper()
	found := consentForm.FindStringSubmatch(r.text)
	if r.status != http.StatusOK || found == nil {
		t.Fatalf("no consent page: %d %q %s", r.status, r.header.Get("Location"), r.text)
	}
	return b.send(html.UnescapeString(found[1]), url.Values{"action": {answer}, "user": {found[2]}, "organization": {b.organization}}, header...)
}

func refreshBy(a oidcClient, token, resource string) url.Values {
	form := url.Values{"grant_type": {"refresh_token"}, "client_id": {a.id}, "refresh_token": {token}}
	if resource != "" {
		form.Set("resource", resource)
	}
	return form
}

// An MCP client signs an operator in to Deck by itself: it registers, the
// operator allows it on ward's page, and it gets the tokens that Deck gets, in a
// session of its own.
func TestMCPClientSignsIn(t *testing.T) {
	dsn := casktest.URL(t, "WARD_TEST_DATABASE_URL")
	made, err := bootstrapWard(t, dsn, bootstrap.Request{ConsoleURL: consoleURL, Username: "root"})
	if err != nil {
		t.Fatal(err)
	}
	h := startReplica(t, issuer, dsn, mcpSetting)
	c := h.c
	consoleID := made.ClientID.String()
	console := oidcClient{id: consoleID, redirect: consoleURL + "/", verifier: strings.Repeat("v", 50)}
	const own = "a password of my own"
	chooseOwn(t, h, console, made.Password, own)
	// The strictest policy there is.
	if r := c.do("POST", "/v1/apps/"+consoleID+":setLoginPolicy", admin(), `{"maxSessions":1}`); r.body["loginPolicy"] == nil {
		t.Fatalf("login policy: %d %v", r.status, r.body)
	}

	// Discovery, by either specification.
	b := newBrowser(h)
	metadata := b.send("/.well-known/oauth-authorization-server", nil)
	openID := b.send("/.well-known/openid-configuration", nil)
	found := metadata.json(t)
	if metadata.status != http.StatusOK || metadata.text != openID.text || found["issuer"] != issuer || found["registration_endpoint"] != issuer+"/oauth2/register" ||
		!slices.Contains(found["code_challenge_methods_supported"].([]any), any("S256")) || !slices.Contains(found["token_endpoint_auth_methods_supported"].([]any), any("none")) ||
		found["authorization_response_iss_parameter_supported"] != true {
		t.Fatalf("metadata: %d %s", metadata.status, metadata.text)
	}
	if r := c.do("POST", "/oauth2/register", nil, `{"client_name":"x","redirect_uris":["https://evil.test/callback"]}`); r.status != http.StatusBadRequest || r.body["error"] != "invalid_redirect_uri" {
		t.Fatalf("another site's redirect: %d %v", r.status, r.body)
	}
	claude := registerClient(t, h, "Claude Code <deck>", "http://localhost:3118/callback")
	other := registerClient(t, h, "Other", webClient)

	// What it may not ask for.
	for _, bad := range []string{
		claude.asksFor(deckMCP, "redirect_uri", "https://evil.test/callback"), claude.asksFor(deckMCP, "redirect_uri", webClient),
		claude.asksFor(deckMCP, "redirect_uri", "http://127.0.0.1:3118/callback"), claude.asksFor(deckMCP, "client_id", "mcp_0193f5a0-0000-7000-8000-000000000000"),
		// An app's ID does not take a client's redirect URI.
		claude.asksFor(deckMCP, "client_id", consoleID),
	} {
		if r := b.send(bad, nil); r.status != http.StatusBadRequest || r.header.Get("Location") != "" {
			t.Fatalf("%s: %d %q", bad, r.status, r.header.Get("Location"))
		}
	}
	for _, resource := range []string{"", deckMCP + "/other", "https://evil.test/mcp", consoleID} {
		if to := b.send(claude.asksFor(resource), nil).location(t); to.Query().Get("error") != "invalid_target" || to.Query().Get("iss") != issuer {
			t.Fatalf("resource %q: %s", resource, to)
		}
	}

	// Signing in, and then being asked. Claude Code picks a port as it starts.
	claude.redirect = "http://localhost:50123/callback"
	login := b.send(claude.asksFor(deckMCP), nil).location(t)
	if login.Path != "/oauth2/login" {
		t.Fatalf("signed out: %s", login)
	}
	back := b.send(login.String(), passwordForm("root", own)).location(t).String()
	asked := b.send(back, nil)
	asked.shows(t, http.StatusOK, "Claude Code &lt;deck&gt;", "localhost:50123", "root", "not verified")
	if asked.header.Get("X-Frame-Options") != "DENY" || !strings.Contains(asked.header.Get("Content-Security-Policy"), "frame-ancestors 'none'") {
		t.Fatalf("headers: %v", asked.header)
	}
	b.send(back, nil, "Accept-Language", "zh-CN").shows(t, http.StatusOK, "允许这个程序代表你操作吗")
	if r := b.answers(asked, "allow", "Origin", "https://evil.test"); r.status != http.StatusForbidden {
		t.Fatalf("another site's answer: %d", r.status)
	}
	if to := b.answers(asked, "refuse").location(t); to.Host != "localhost:50123" || to.Query().Get("error") != "access_denied" || to.Query().Has("code") {
		t.Fatalf("refused: %s", to)
	}
	// A browser that is signed on, as Deck's is, is asked all the same.
	deckCode := codeOf(t, b.send(console.authorize("prompt", "none"), nil), console)
	deck := b.send("/oauth2/token", console.exchange(deckCode)).json(t)
	deckRefresh, _ := deck["refresh_token"].(string)
	if deckRefresh == "" {
		t.Fatalf("Deck: %v", deck)
	}
	if to := b.send(claude.asksFor(deckMCP, "prompt", "none"), nil).location(t); to.Query().Get("error") != "consent_required" {
		t.Fatalf("without asking: %s", to)
	}
	code := codeOf(t, b.answers(b.send(claude.asksFor(deckMCP), nil), "allow"), claude)

	// The code is the client's, for the resource and its verifier.
	exchange := func(a oidcClient, code, resource string) url.Values {
		form := a.exchange(code)
		if resource != "" {
			form.Set("resource", resource)
		}
		return form
	}
	asApp := claude
	asApp.id = consoleID
	asOther := other
	asOther.redirect = claude.redirect
	guessed := claude
	guessed.verifier = strings.Repeat("x", 50)
	elsewhere := claude
	elsewhere.redirect = "http://localhost:3118/callback"
	gone := claude
	gone.id = "mcp_0193f5a0-0000-7000-8000-000000000000"
	for name, tc := range map[string]struct {
		form url.Values
		want string
	}{
		"the app's ID":         {exchange(asApp, code, deckMCP), "invalid_grant"},
		"another client's":     {exchange(asOther, code, deckMCP), "invalid_grant"},
		"another verifier":     {exchange(guessed, code, deckMCP), "invalid_grant"},
		"another redirect URI": {exchange(elsewhere, code, deckMCP), "invalid_grant"},
		"another resource":     {exchange(claude, code, deckMCP+"/other"), "invalid_target"},
		"an unknown client":    {exchange(gone, code, deckMCP), "invalid_client"},
		"with a secret":        {withParameter(exchange(claude, code, deckMCP), "client_secret", "sk_x"), "invalid_client"},
	} {
		if r := b.send("/oauth2/token", tc.form); r.json(t)["error"] != tc.want {
			t.Errorf("%s: %d %s", name, r.status, r.text)
		}
	}
	traded := b.send("/oauth2/token", exchange(claude, code, deckMCP), "User-Agent", "claude-code/2.1")
	tokens := traded.json(t)
	access, _ := tokens["access_token"].(string)
	refresh, _ := tokens["refresh_token"].(string)
	if traded.status != http.StatusOK || access == "" || refresh == "" || tokens["id_token"] != nil || tokens["scope"] != "offline_access" || traded.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("tokens: %d %s", traded.status, traded.text)
	}

	// The access token is one of the app's: its user is the operator.
	claims, decks := claimsOf(t, access), claimsOf(t, deck["access_token"].(string))
	if claims["aud"] != consoleID || claims["sub"] != decks["sub"] || claims["iss"] != issuer || claims["sid"] == decks["sid"] || len(claims) != len(decks) {
		t.Fatalf("claims %v, Deck's %v", claims, decks)
	}
	bearer := map[string]string{rpc.AppHeader: consoleID, "Authorization": "Bearer " + access}
	if r := c.do("GET", "/v1/apps", bearer, ""); r.status != http.StatusOK {
		t.Fatalf("as the operator: %d %v", r.status, r.body)
	}

	// Its session is listed by its name, beside Deck's, which one session at
	// most leaves open.
	sessions := func(as map[string]string) map[string]map[string]any {
		listed := map[string]map[string]any{}
		all, _ := c.do("GET", "/v1/me/sessions", as, "").body["sessions"].([]any)
		for _, s := range all {
			one := s.(map[string]any)
			device, _ := one["device"].(map[string]any)
			name, _ := device["name"].(string)
			if one["singleSignOn"] == true {
				name = "ward"
			}
			listed[cmp.Or(name, "Deck")] = one
		}
		return listed
	}
	listed := sessions(bearer)
	if its := listed["Claude Code <deck>"]; its == nil || its["current"] != true || its["userAgent"] != "claude-code/2.1" || listed["Deck"] == nil || listed["ward"] == nil {
		t.Fatalf("sessions: %v", listed)
	}

	// The refresh token is the client's alone.
	for name, tc := range map[string]struct {
		form url.Values
		want string
	}{
		"the app's ID":      {refreshBy(console, refresh, ""), "invalid_grant"},
		"another client's":  {refreshBy(other, refresh, deckMCP), "invalid_grant"},
		"another resource":  {refreshBy(claude, refresh, deckMCP+"/other"), "invalid_target"},
		"a bad resource":    {refreshBy(claude, refresh, "deck"), "invalid_target"},
		"an unknown client": {refreshBy(gone, refresh, deckMCP), "invalid_client"},
		"Deck's token":      {refreshBy(claude, deckRefresh, deckMCP), "invalid_grant"},
	} {
		if r := b.send("/oauth2/token", tc.form); r.json(t)["error"] != tc.want {
			t.Errorf("refresh, %s: %d %s", name, r.status, r.text)
		}
	}
	if r := c.do("POST", "/v1/sessions:refresh", map[string]string{rpc.AppHeader: consoleID}, `{"refreshToken":"`+refresh+`"}`); r.status != http.StatusUnauthorized {
		t.Errorf("over the API: %d %v", r.status, r.body)
	}
	for _, form := range []url.Values{{"client_id": {other.id}, "token": {refresh}}, {"client_id": {consoleID}, "token": {refresh}}} {
		if r := b.send("/oauth2/revoke", form); r.status != http.StatusOK {
			t.Errorf("revoke: %d %s", r.status, r.text)
		}
	}
	rotated, _ := b.send("/oauth2/token", refreshBy(claude, refresh, deckMCP)).json(t)["refresh_token"].(string)
	if rotated == "" {
		t.Fatal("no new refresh token")
	}

	// Signing out of Deck in the browser leaves the client signed in.
	if r := b.send("/oauth2/logout?client_id="+consoleID, url.Values{"action": {"logout"}}); r.status != http.StatusOK {
		t.Fatalf("logout: %d %s", r.status, r.text)
	}
	if r := b.send("/oauth2/token", refreshBy(console, deckRefresh, "")); r.json(t)["error"] != "invalid_grant" {
		t.Fatalf("Deck after signing out: %s", r.text)
	}
	if left := sessions(bearer); left["Deck"] != nil || left["Claude Code <deck>"] == nil {
		t.Fatalf("after signing out: %v", left)
	}

	// Replaying the code ends what it gave.
	if r := b.send("/oauth2/token", exchange(claude, code, deckMCP)); r.json(t)["error"] != "invalid_grant" {
		t.Fatalf("a replay: %s", r.text)
	}
	if r := b.send("/oauth2/token", refreshBy(claude, rotated, deckMCP)); r.json(t)["error"] != "invalid_grant" {
		t.Fatalf("after the replay: %s", r.text)
	}
	if r := c.do("GET", "/v1/me", bearer, ""); r.status != http.StatusUnauthorized {
		t.Fatalf("its access token after the replay: %d", r.status)
	}

	// So does replaying a refresh token, and the client ends its own session.
	signIn := func() (string, string) {
		b := newBrowser(h)
		b.send(b.send(claude.asksFor(deckMCP), nil).location(t).String(), passwordForm("root", own))
		got := b.send("/oauth2/token", exchange(claude, codeOf(t, b.answers(b.send(claude.asksFor(deckMCP), nil), "allow"), claude), "")).json(t)
		access, _ := got["access_token"].(string)
		refresh, _ := got["refresh_token"].(string)
		if access == "" || refresh == "" {
			t.Fatalf("signing in again: %v", got)
		}
		return access, refresh
	}
	_, first := signIn()
	second, _ := b.send("/oauth2/token", refreshBy(claude, first, "")).json(t)["refresh_token"].(string)
	time.Sleep(1100 * time.Millisecond) // past tokens.refresh_reuse_grace
	for _, token := range []string{first, second} {
		if r := b.send("/oauth2/token", refreshBy(claude, token, deckMCP)); r.json(t)["error"] != "invalid_grant" {
			t.Fatalf("a replayed refresh token: %s", r.text)
		}
	}
	_, last := signIn()
	if r := b.send("/oauth2/revoke", url.Values{"client_id": {claude.id}, "token": {last}}); r.status != http.StatusOK {
		t.Fatalf("revoke: %d %s", r.status, r.text)
	}
	if r := b.send("/oauth2/token", refreshBy(claude, last, deckMCP)); r.json(t)["error"] != "invalid_grant" {
		t.Fatalf("after revoking: %s", r.text)
	}

	// The user ends it from the list, as any session of theirs.
	ended, _ := signIn()
	as := map[string]string{rpc.AppHeader: consoleID, "Authorization": "Bearer " + ended}
	id, _ := sessions(as)["Claude Code <deck>"]["sessionId"].(string)
	if r := c.do("POST", "/v1/me/sessions/"+id+":revoke", as, `{}`); r.status != http.StatusOK {
		t.Fatalf("revoke from the list: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/me", as, ""); r.status != http.StatusUnauthorized {
		t.Fatalf("after revoking from the list: %d", r.status)
	}

	// A client works for the organization that the user picks, for as long as
	// they are in it: Deck's console switches between them, and a client that
	// signs in again does.
	rootID, _ := claims["sub"].(string)
	onConsole := admin()
	onConsole[rpc.ForAppHeader] = consoleID
	acme, _ := c.do("POST", "/v1/organizations", onConsole, `{"name":"Acme"}`).body["organizationId"].(string)
	member := "/v1/organizations/" + acme + "/members/" + rootID
	if r := c.do("POST", member+":set", onConsole, `{"roles":["credential_admin"]}`); acme == "" || r.status != http.StatusOK {
		t.Fatalf("a member of Acme: %d %v", r.status, r.body)
	}
	picking := newBrowser(h)
	picking.organization = acme
	picking.send(picking.send(claude.asksFor(deckMCP), nil).location(t).String(), passwordForm("root", own))
	page := picking.send(claude.asksFor(deckMCP), nil)
	page.shows(t, http.StatusOK, `<option value="`+acme+`" selected>Acme</option>`)
	got := b.send("/oauth2/token", exchange(claude, codeOf(t, picking.answers(page, "allow"), claude), deckMCP)).json(t)
	forAcme, _ := got["access_token"].(string)
	its := claimsOf(t, forAcme)
	if roles, _ := its["org_roles"].([]any); its["org_id"] != acme || !slices.Equal(roles, []any{"credential_admin"}) {
		t.Fatalf("for Acme: %v", its)
	}
	mine := c.tool(forAcme, "list_my_organizations", nil)
	if found, _ := mine.body["organizations"].([]any); mine.isError || len(found) != 1 {
		t.Errorf("the operator's organizations: %+v", mine)
	}
	next := b.send("/oauth2/token", refreshBy(claude, got["refresh_token"].(string), "")).json(t)
	if its := claimsOf(t, next["access_token"].(string)); its["org_id"] != acme {
		t.Errorf("refreshed: %v", its)
	}
	if r := c.do("POST", member+":remove", onConsole, `{}`); r.status != http.StatusOK {
		t.Fatalf("leaving Acme: %d %v", r.status, r.body)
	}
	next = b.send("/oauth2/token", refreshBy(claude, next["refresh_token"].(string), "")).json(t)
	if its := claimsOf(t, next["access_token"].(string)); its["org_id"] != nil || its["org_roles"] != nil {
		t.Errorf("after leaving Acme: %v", its)
	}
	h.secretsStayOutOfLogs(t, code, access, refresh, rotated, claude.verifier, own, forAcme)
}

func withParameter(form url.Values, key, value string) url.Values {
	form.Set(key, value)
	return form
}

// Without a configured resource, ward has none of it.
func TestMCPOff(t *testing.T) {
	h := start(t)
	b := newBrowser(h)
	if doc := b.send("/.well-known/openid-configuration", nil).json(t); doc["registration_endpoint"] != nil {
		t.Errorf("metadata: %v", doc)
	}
	if r := b.send("/.well-known/oauth-authorization-server", nil); r.status != http.StatusNotFound {
		t.Errorf("RFC 8414 metadata: %d", r.status)
	}
	for _, path := range []string{"/oauth2/register", "/oauth2/consent"} {
		if r := h.c.do("POST", path, nil, `{"redirect_uris":["http://localhost/callback"]}`); r.status != http.StatusNotFound && r.status != http.StatusMethodNotAllowed {
			t.Errorf("%s: %d %v", path, r.status, r.body)
		}
	}
}

// Registrations of one address are few.
func TestMCPRegistrationLimit(t *testing.T) {
	h := start(t, mcpSetting, "[rate_limits]\nclient_registrations = \"2/1h burst=2\"\n")
	from := map[string]string{"X-Forwarded-For": "203.0.113.9"}
	const body = `{"redirect_uris":["http://localhost/callback"]}`
	for range 2 {
		if r := h.c.do("POST", "/oauth2/register", from, body); r.status != http.StatusCreated || r.body["client_name"] != "MCP client" {
			t.Fatalf("register: %d %v", r.status, r.body)
		}
	}
	if r := h.c.do("POST", "/oauth2/register", from, body); r.status != http.StatusTooManyRequests || r.header.Get("Retry-After") == "" {
		t.Fatalf("a third: %d %v", r.status, r.body)
	}
	if r := h.c.do("POST", "/oauth2/register", nil, body); r.status != http.StatusCreated {
		t.Fatalf("from elsewhere: %d %v", r.status, r.body)
	}
}
