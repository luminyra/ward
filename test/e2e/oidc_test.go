//go:build integration

package e2e

import (
	"cmp"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/ward/internal/domain/factor/factortest"
	"github.com/luminyra/ward/internal/domain/passkey/passkeytest"
	"github.com/luminyra/ward/internal/port/rpc"
)

// browser follows ward's pages as one does, with its own cookies, and leaves
// redirects to the test.
type browser struct {
	h       *harness
	cookies map[string]string
	// agent, if set, is the browser's User-Agent.
	agent string
	// organization is what it picks on a consent page, if anything.
	organization string
}

func newBrowser(h *harness) *browser { return &browser{h: h, cookies: map[string]string{}} }

type pageResponse struct {
	status int
	header http.Header
	text   string
}

// location is where the response sends the browser.
func (r pageResponse) location(t *testing.T) *url.URL {
	t.Helper()
	to, err := url.Parse(r.header.Get("Location"))
	if err != nil || to.String() == "" || r.status != http.StatusSeeOther {
		t.Fatalf("not a redirect: %d %q %s", r.status, r.header.Get("Location"), r.text)
	}
	return to
}

var noRedirects = &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// send makes a request to a path or to a URL of the issuer, posting form if
// it is not nil.
func (b *browser) send(target string, form url.Values, header ...string) pageResponse {
	t := b.h.c.t
	t.Helper()
	method, body := http.MethodGet, ""
	if form != nil {
		method, body = http.MethodPost, form.Encode()
	}
	req, err := http.NewRequestWithContext(t.Context(), method, b.h.c.base+strings.TrimPrefix(target, issuer), strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		// A browser says where a form of ward's was; the other posts are of
		// an app's backend.
		if !strings.Contains(target, "/oauth2/token") && !strings.Contains(target, "/oauth2/revoke") {
			req.Header.Set("Origin", issuer)
		}
	}
	req.Header.Set("User-Agent", cmp.Or(b.agent, "e2e browser"))
	n := b.h.c.next.Add(1)
	req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.19.%d.%d", n/250, n%250+1))
	for name, value := range b.cookies {
		req.AddCookie(&http.Cookie{Name: name, Value: value})
	}
	for i := 0; i < len(header); i += 2 {
		if header[i+1] == "" {
			req.Header.Del(header[i])
		} else {
			req.Header.Set(header[i], header[i+1])
		}
	}
	resp, err := noRedirects.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	for _, c := range resp.Cookies() {
		if c.MaxAge < 0 {
			delete(b.cookies, c.Name)
		} else {
			b.cookies[c.Name] = c.Value
		}
	}
	return pageResponse{status: resp.StatusCode, header: resp.Header, text: string(raw)}
}

func (r pageResponse) json(t *testing.T) map[string]any {
	t.Helper()
	var body map[string]any
	if err := json.Unmarshal([]byte(r.text), &body); err != nil {
		t.Fatalf("not JSON: %d %q", r.status, r.text)
	}
	return body
}

// oidcClient is an app that signs its users in at ward.
type oidcClient struct {
	id, redirect, verifier string
}

func (a oidcClient) authorize(extra ...string) string {
	challenge := sha256.Sum256([]byte(a.verifier))
	q := url.Values{
		"client_id": {a.id}, "redirect_uri": {a.redirect}, "response_type": {"code"}, "scope": {"openid email profile"},
		"state": {"the state"}, "nonce": {"the nonce"},
		"code_challenge": {base64.RawURLEncoding.EncodeToString(challenge[:])}, "code_challenge_method": {"S256"},
	}
	for i := 0; i < len(extra); i += 2 {
		q.Set(extra[i], extra[i+1])
	}
	return "/oauth2/authorize?" + q.Encode()
}

func (a oidcClient) exchange(code string) url.Values {
	return url.Values{
		"grant_type": {"authorization_code"}, "client_id": {a.id}, "code": {code}, "redirect_uri": {a.redirect},
		"code_verifier": {a.verifier},
	}
}

// newClient makes an app of the pool of share, or of its own, that signs in
// at ward.
func newClient(t *testing.T, h *harness, name, share string) oidcClient {
	t.Helper()
	body := `{"name":"` + name + `"}`
	if share != "" {
		body = `{"name":"` + name + `","shareUsersWith":"` + share + `"}`
	}
	created := h.c.do("POST", "/v1/apps", admin(), body)
	a := oidcClient{id: created.body["appId"].(string), redirect: appOrigin + "/callback", verifier: rand.Text() + rand.Text()}
	h.c.do("POST", "/v1/apps/"+a.id+":setAllowedOrigins", admin(), `{"allowedOrigins":["`+appOrigin+`"]}`)
	set := h.c.do("POST", "/v1/apps/"+a.id+":setRedirectURIs", admin(),
		`{"redirectUris":["`+a.redirect+`","http://127.0.0.1/callback"],"postLogoutRedirectUris":["`+appOrigin+`/bye"]}`)
	if uris, _ := set.body["redirectUris"].([]any); set.status != http.StatusOK || len(uris) != 2 {
		t.Fatalf("set redirect URIs: %d %v", set.status, set.body)
	}
	return a
}

func passwordForm(identifier, password string) url.Values {
	return url.Values{"action": {"password"}, "identifier": {identifier}, "password": {password}}
}

var hidden = regexp.MustCompile(`name="challenge_id" value="([^"]+)"`)

func challengeOn(t *testing.T, r pageResponse) string {
	t.Helper()
	found := hidden.FindStringSubmatch(r.text)
	if r.status != http.StatusOK || found == nil {
		t.Fatalf("no challenge: %d %s", r.status, r.text)
	}
	return found[1]
}

// codeOf returns the code of a redirect back to the app.
func codeOf(t *testing.T, r pageResponse, a oidcClient) string {
	t.Helper()
	to := r.location(t)
	q := to.Query()
	if !strings.HasPrefix(to.String(), a.redirect+"?") || q.Get("code") == "" || q.Get("state") != "the state" || q.Get("iss") != issuer {
		t.Fatalf("back to the app: %s", to)
	}
	return q.Get("code")
}

// An app signs its users in at ward's login page: the authorization code flow
// with PKCE, single sign-on across the apps of a pool, and signing out.
func TestSignInAtWard(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	shop := newClient(t, h, "Shop", "")
	blog := newClient(t, h, "Blog", shop.id)
	if r := c.do("POST", "/v1/apps/"+shop.id+":setRedirectURIs", admin(), `{"redirectUris":["http://app.example.com/callback"]}`); r.status != http.StatusBadRequest {
		t.Fatalf("plain http: %d %v", r.status, r.body)
	}
	made := c.do("POST", "/v1/apps/"+shop.id+"/users", admin(),
		`{"username":"ada","email":"ada@example.test","displayName":"Ada","passwordHash":"`+bcryptOf(t)+`"}`)
	userID, _ := made.body["userId"].(string)
	b := newBrowser(h)

	found := b.send("/.well-known/openid-configuration", nil).json(t)
	algorithms, _ := found["id_token_signing_alg_values_supported"].([]any)
	if found["issuer"] != issuer || found["authorization_endpoint"] != issuer+"/oauth2/authorize" ||
		found["jwks_uri"] != issuer+"/oauth2/jwks.json" || !slices.Equal(algorithms, []any{"ES256"}) {
		t.Fatalf("discovery: %v", found)
	}

	// ID tokens have a key of their own, which the API's key set leaves out.
	published, ofAPI := b.send("/oauth2/jwks.json", nil).json(t), b.send("/.well-known/jwks.json", nil).json(t)
	if all, own := published["keys"].([]any), ofAPI["keys"].([]any); len(all) != 2 || len(own) != 1 {
		t.Fatalf("keys: %v and %v", published, ofAPI)
	}

	// What names no app and redirect URI of one is sent nowhere.
	for _, bad := range []string{
		shop.authorize("client_id", "nope"), shop.authorize("redirect_uri", "https://evil.test/callback"),
		shop.authorize() + "&redirect_uri=https%3A%2F%2Fevil.test", "/oauth2/authorize",
	} {
		if r := b.send(bad, nil); r.status != http.StatusBadRequest || r.header.Get("Location") != "" {
			t.Fatalf("%s: %d %q", bad, r.status, r.header.Get("Location"))
		}
	}
	// Any other fault goes back to the app.
	for want, bad := range map[string]string{
		"unsupported_response_type": shop.authorize("response_type", "token"),
		"invalid_request":           shop.authorize("code_challenge_method", "plain"),
		"login_required":            shop.authorize("prompt", "none"),
		"request_not_supported":     shop.authorize("request", "a.b.c"),
	} {
		to := b.send(bad, nil).location(t)
		if to.Query().Get("error") != want || to.Query().Get("state") != "the state" || to.Query().Get("iss") != issuer {
			t.Errorf("%s: %s", want, to)
		}
	}
	// A native app's port is its own.
	native := oidcClient{id: shop.id, redirect: "http://127.0.0.1:50123/callback", verifier: shop.verifier}
	if to := b.send(native.authorize(), nil).location(t); to.Path != "/oauth2/login" {
		t.Errorf("a loopback port: %s", to)
	}

	login := b.send(shop.authorize("login_hint", "ada"), nil).location(t).String()
	page := b.send(login, nil)
	if page.status != http.StatusOK || !strings.Contains(page.text, "Sign in to Shop") || !strings.Contains(page.text, `value="ada"`) ||
		!strings.Contains(page.header.Get("Content-Security-Policy"), "frame-ancestors 'none'") || page.header.Get("Cache-Control") != "no-store" {
		t.Fatalf("login page: %d %v %s", page.status, page.header, page.text)
	}
	// Only ward's own page signs a browser in.
	if r := b.send(login, passwordForm("ada", password), "Origin", "https://evil.test"); r.status != http.StatusForbidden {
		t.Fatalf("another site's post: %d", r.status)
	}
	wrong := b.send(login, passwordForm("ada", "nope"), "Accept-Language", "zh-CN")
	if wrong.status != http.StatusUnauthorized || !strings.Contains(wrong.text, "账号或密码错误") || !strings.Contains(wrong.text, `value="ada"`) || len(b.cookies) != 0 {
		t.Fatalf("a wrong password: %d %s", wrong.status, wrong.text)
	}
	in := b.send(login, passwordForm("ada", password))
	back := in.location(t).String()
	cookieName := "__Host-ward_sso_" + shop.id
	set := in.header.Get("Set-Cookie")
	if b.cookies[cookieName] == "" || !strings.Contains(set, "HttpOnly") || !strings.Contains(set, "Secure") || !strings.Contains(set, "SameSite=Lax") {
		t.Fatalf("the sign-on cookie: %q", set)
	}
	signOnToken := b.cookies[cookieName]
	code := codeOf(t, b.send(back, nil), shop)

	// The app trades the code from its pages.
	wrongVerifier := shop.exchange(code)
	wrongVerifier.Set("code_verifier", rand.Text()+rand.Text())
	if r := b.send("/oauth2/token", wrongVerifier, "Origin", appOrigin); r.json(t)["error"] != "invalid_grant" {
		t.Fatalf("another verifier: %s", r.text)
	}
	if r := b.send("/oauth2/token", shop.exchange(code), "Origin", "https://evil.test"); r.status != http.StatusForbidden {
		t.Fatalf("another origin: %d", r.status)
	}
	traded := b.send("/oauth2/token", shop.exchange(code), "Origin", appOrigin)
	tokens := traded.json(t)
	access, _ := tokens["access_token"].(string)
	refresh, _ := tokens["refresh_token"].(string)
	idToken, _ := tokens["id_token"].(string)
	if traded.status != http.StatusOK || access == "" || refresh == "" || idToken == "" || tokens["token_type"] != "Bearer" ||
		tokens["scope"] != "openid email profile" || traded.header.Get("Access-Control-Allow-Origin") != appOrigin {
		t.Fatalf("tokens: %d %s", traded.status, traded.text)
	}
	claims := claimsOf(t, idToken)
	if claims["sub"] != userID || claims["aud"] != shop.id || claims["iss"] != issuer || claims["nonce"] != "the nonce" ||
		claims["email"] != "ada@example.test" || claims["preferred_username"] != "ada" || claims["name"] != "Ada" || claims["sid"] == "" {
		t.Fatalf("ID token: %v", claims)
	}
	bearer := func(token string) map[string]string {
		return map[string]string{rpc.AppHeader: shop.id, "Authorization": "Bearer " + token}
	}
	if r := c.do("GET", "/v1/me", bearer(access), ""); r.status != http.StatusOK {
		t.Fatalf("the access token: %d %v", r.status, r.body)
	}
	// An ID token is for the app to read, not to act with.
	if r := c.do("GET", "/v1/me", bearer(idToken), ""); r.status != http.StatusUnauthorized {
		t.Fatalf("an ID token as access token: %d %v", r.status, r.body)
	}
	who := b.send("/oauth2/userinfo", nil, "Authorization", "Bearer "+access)
	if info := who.json(t); info["sub"] != userID || info["email"] != "ada@example.test" || info["preferred_username"] != "ada" {
		t.Fatalf("userinfo: %d %s", who.status, who.text)
	}
	if r := b.send("/oauth2/userinfo", nil, "Authorization", "Bearer "+idToken); r.status != http.StatusUnauthorized ||
		!strings.Contains(r.header.Get("WWW-Authenticate"), "invalid_token") {
		t.Fatalf("userinfo of an ID token: %d", r.status)
	}
	// The sign-on is no app's session: its token refreshes nothing.
	stolen := url.Values{"grant_type": {"refresh_token"}, "client_id": {shop.id}, "refresh_token": {signOnToken}}
	if r := b.send("/oauth2/token", stolen); r.json(t)["error"] != "invalid_grant" {
		t.Fatalf("the sign-on's token: %s", r.text)
	}

	// The other app of the pool is signed in without asking.
	blogCode := codeOf(t, b.send(blog.authorize("prompt", "none"), nil), blog)
	// Its backend trades it with a secret key.
	key := c.do("POST", "/v1/apps/"+blog.id+"/secretKeys", admin(), `{}`)
	secret, _ := key.body["secret"].(string)
	basic := "Basic " + base64.StdEncoding.EncodeToString([]byte(blog.id+":"+url.QueryEscape(secret)))
	confidential := blog.exchange(blogCode)
	confidential.Del("client_id")
	if r := b.send("/oauth2/token", confidential, "Authorization", "Basic "+base64.StdEncoding.EncodeToString([]byte(blog.id+":nope"))); r.status != http.StatusUnauthorized || r.json(t)["error"] != "invalid_client" {
		t.Fatalf("a wrong secret: %d %s", r.status, r.text)
	}
	if r := b.send("/oauth2/token", confidential, "Origin", appOrigin, "Authorization", basic); r.status != http.StatusBadRequest {
		t.Fatalf("a secret in a browser: %d %s", r.status, r.text)
	}
	blogged := b.send("/oauth2/token", confidential, "Authorization", basic, "User-Agent", "blog's backend")
	blogRefresh, _ := blogged.json(t)["refresh_token"].(string)
	if blogged.status != http.StatusOK || blogRefresh == "" {
		t.Fatalf("with a secret: %d %s", blogged.status, blogged.text)
	}
	// A backend speaks for all its users: with its key, their number counts
	// against no address, and its own is not taken for theirs.
	const one = "203.0.113.9"
	unknown := url.Values{"grant_type": {"refresh_token"}, "refresh_token": {"x"}}
	for range 40 {
		if r := b.send("/oauth2/token", unknown, "Authorization", basic, "X-Forwarded-For", one); r.status != http.StatusBadRequest {
			t.Fatalf("a backend's call: %d %s", r.status, r.text)
		}
	}
	unknown.Set("client_id", blog.id)
	limited := 0
	for range 40 {
		if r := b.send("/oauth2/token", unknown, "X-Forwarded-For", one); r.status == http.StatusTooManyRequests && r.json(t)["error"] == "temporarily_unavailable" {
			limited++
		}
	}
	if limited == 0 {
		t.Error("an app without a key was not limited")
	}
	// What was got with a secret key is refreshed with it, and a try without
	// leaves the token good.
	rotate := url.Values{"grant_type": {"refresh_token"}, "client_id": {blog.id}, "refresh_token": {blogRefresh}}
	if r := b.send("/oauth2/token", rotate); r.status != http.StatusUnauthorized || r.json(t)["error"] != "invalid_client" {
		t.Fatalf("without the secret: %d %s", r.status, r.text)
	}
	if r := c.do("POST", "/v1/sessions:refresh", map[string]string{rpc.AppHeader: blog.id}, `{"refreshToken":"`+blogRefresh+`"}`); r.status != http.StatusUnauthorized ||
		reason(r) != "CLIENT_AUTHENTICATION_REQUIRED" {
		t.Fatalf("without the secret: %d %v", r.status, r.body)
	}
	rotate.Del("client_id")
	rotated := b.send("/oauth2/token", rotate, "Authorization", basic)
	if blogRefresh, _ = rotated.json(t)["refresh_token"].(string); blogRefresh == "" {
		t.Fatalf("with the secret: %d %s", rotated.status, rotated.text)
	}
	viaAPI := c.do("POST", "/v1/sessions:refresh", map[string]string{"Authorization": "Bearer " + secret}, `{"refreshToken":"`+blogRefresh+`"}`)
	if blogRefresh, _ = viaAPI.body["refreshToken"].(string); blogRefresh == "" {
		t.Fatalf("by the backend: %d %v", viaAPI.status, viaAPI.body)
	}
	listed := c.do("GET", "/v1/me/sessions", bearer(access), "")
	all, _ := listed.body["sessions"].([]any)
	signOns := slices.DeleteFunc(slices.Clone(all), func(s any) bool { return s.(map[string]any)["singleSignOn"] != true })
	if len(all) != 3 || len(signOns) != 1 || strings.Contains(fmt.Sprint(all), "backend") {
		t.Fatalf("sessions: %v", listed.body)
	}

	refreshForm := func(a oidcClient, token string) url.Values {
		return url.Values{"grant_type": {"refresh_token"}, "client_id": {a.id}, "refresh_token": {token}}
	}
	again := b.send("/oauth2/token", refreshForm(shop, refresh)).json(t)
	refresh, _ = again["refresh_token"].(string)
	if refresh == "" || again["id_token"] != nil {
		t.Fatalf("refresh: %v", again)
	}

	// A code traded twice ends what it was traded for.
	twice := codeOf(t, b.send(shop.authorize(), nil), shop)
	first := b.send("/oauth2/token", shop.exchange(twice)).json(t)
	if r := b.send("/oauth2/token", shop.exchange(twice)); r.json(t)["error"] != "invalid_grant" {
		t.Fatalf("a code used twice: %s", r.text)
	}
	if r := b.send("/oauth2/token", refreshForm(shop, first["refresh_token"].(string))); r.json(t)["error"] != "invalid_grant" {
		t.Fatalf("after reuse: %s", r.text)
	}
	// Revoking signs one app's session out.
	third := b.send("/oauth2/token", shop.exchange(codeOf(t, b.send(shop.authorize(), nil), shop))).json(t)
	if r := b.send("/oauth2/revoke", url.Values{"client_id": {shop.id}, "token": {third["refresh_token"].(string)}}); r.status != http.StatusOK {
		t.Fatalf("revoke: %d %s", r.status, r.text)
	}
	if r := b.send("/oauth2/token", refreshForm(shop, third["refresh_token"].(string))); r.json(t)["error"] != "invalid_grant" {
		t.Fatalf("after revoking: %s", r.text)
	}

	// Asked to, the user signs in again.
	for _, forced := range []string{shop.authorize("prompt", "login"), shop.authorize("max_age", "0")} {
		if to := b.send(forced, nil).location(t); to.Path != "/oauth2/login" {
			t.Fatalf("%s: %s", forced, to)
		}
	}

	// An app may say whom it expects.
	codeOf(t, b.send(shop.authorize("id_token_hint", idToken, "prompt", "none"), nil), shop)
	c.do("POST", "/v1/apps/"+shop.id+"/users", admin(), `{"username":"bob","passwordHash":"`+bcryptOf(t)+`"}`)
	others := newBrowser(h)
	entered := others.send(others.send(shop.authorize(), nil).location(t).String(), passwordForm("bob", password))
	bobs := codeOf(t, others.send(entered.location(t).String(), nil), shop)
	bobsID, _ := others.send("/oauth2/token", shop.exchange(bobs)).json(t)["id_token"].(string)
	if to := b.send(shop.authorize("id_token_hint", bobsID, "prompt", "none"), nil).location(t); to.Query().Get("error") != "login_required" {
		t.Fatalf("a hint of another user: %s", to)
	}
	if to := b.send(shop.authorize("nonce", "a\x00b"), nil).location(t); to.Query().Get("error") != "invalid_request" {
		t.Fatalf("a NUL in the nonce: %s", to)
	}
	// The same user signing in again keeps what the browser signed in to
	// within reach of signing out.
	reentered := b.send(b.send(shop.authorize("prompt", "login"), nil).location(t).String(), passwordForm("ada", password))
	codeOf(t, b.send(reentered.location(t).String(), nil), shop)
	signOnAgain := b.cookies[cookieName]
	if signOnAgain == signOnToken {
		t.Fatal("no new sign-on")
	}

	// Without an ID token of the user's, ward asks before signing out.
	asked := b.send("/oauth2/logout?client_id="+shop.id, nil)
	if asked.status != http.StatusOK || !strings.Contains(asked.text, `value="logout"`) || b.cookies[cookieName] == "" {
		t.Fatalf("logout page: %d %s", asked.status, asked.text)
	}
	if r := b.send("/oauth2/logout?client_id="+shop.id, url.Values{"action": {"logout"}}, "Origin", "https://evil.test"); r.status != http.StatusForbidden {
		t.Fatalf("another site's confirmation: %d", r.status)
	}
	bye := "/oauth2/logout?" + url.Values{
		"id_token_hint": {idToken}, "post_logout_redirect_uri": {appOrigin + "/bye"}, "state": {"s"},
	}.Encode()
	if to := b.send(bye, nil).location(t).String(); to != appOrigin+"/bye?state=s" {
		t.Fatalf("after logout: %s", to)
	}
	if b.cookies[cookieName] != "" {
		t.Error("the cookie stays")
	}
	for _, ended := range []url.Values{refreshForm(shop, refresh), refreshForm(blog, blogRefresh)} {
		if r := b.send("/oauth2/token", ended); r.status != http.StatusBadRequest {
			t.Fatalf("a session outlived the sign-on: %d %s", r.status, r.text)
		}
	}
	// The cookie's token is no good either.
	b.cookies[cookieName] = signOnAgain
	if to := b.send(shop.authorize(), nil).location(t); to.Path != "/oauth2/login" {
		t.Fatalf("after logout: %s", to)
	}
	h.secretsStayOutOfLogs(t, password, signOnToken, refresh, code, idToken, secret, shop.verifier)
}

// The login page takes codes, passkeys and second factors as the API does.
func TestLoginPageWays(t *testing.T) {
	t.Parallel()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	h := start(t, "[factors]\nencryption_keys = \""+base64.StdEncoding.EncodeToString(key)+"\"\n")
	c := h.c
	shop := newClient(t, h, "Shop", "")
	c.do("POST", "/v1/apps/"+shop.id+":setSignIn", admin(), `{"methods":["password","code"]}`)
	c.do("POST", "/v1/apps/"+shop.id+":setPasskeys", admin(), `{"rpId":"example.test","origins":["https://www.example.test"]}`)
	c.do("POST", "/v1/apps/"+shop.id+"/users", admin(),
		`{"email":"ada@example.test","emailVerified":true,"passwordHash":"`+bcryptOf(t)+`"}`)

	// A code from the mail.
	b := newBrowser(h)
	login := b.send(shop.authorize(), nil).location(t).String()
	sent := b.send(login, url.Values{"action": {"send_code"}, "identifier": {"ada@example.test"}})
	challenge := challengeOn(t, sent)
	mailed := digits.FindString(h.waitMail(t, "ada@example.test", "Your Shop code").Text)
	enter := url.Values{"action": {"code"}, "challenge_id": {challenge}, "identifier": {"ada@example.test"}, "code": {"nope"}}
	if r := b.send(login, enter); r.status != http.StatusBadRequest || !strings.Contains(r.text, challenge) {
		t.Fatalf("a wrong code: %d %s", r.status, r.text)
	}
	enter.Set("code", mailed)
	codeOf(t, b.send(b.send(login, enter).location(t).String(), nil), shop)

	// A passkey, registered from a page of the app's domain and used on
	// ward's.
	in := c.do("POST", "/v1/sessions:login", map[string]string{rpc.AppHeader: shop.id},
		`{"identifier":"ada@example.test","password":"`+password+`"}`)
	access, _ := in.body["accessToken"].(string)
	me := map[string]string{rpc.AppHeader: shop.id, "Authorization": "Bearer " + access}
	begun := c.do("POST", "/v1/me:beginPasskeyRegistration", me, `{"password":"`+password+`"}`)
	options, _ := begun.body["options"].(map[string]any)
	device := passkeytest.New("https://www.example.test")
	if r := c.do("POST", "/v1/me/passkeys", me, `{"challengeId":"`+begun.body["challengeId"].(string)+`","name":"phone","credential":`+
		string(device.Register(options))+`}`); r.status != http.StatusOK {
		t.Fatalf("register: %d %v", r.status, r.body)
	}
	b = newBrowser(h)
	login = b.send(shop.authorize(), nil).location(t).String()
	if page := b.send(login, nil); !strings.Contains(page.text, "Sign in with a passkey") {
		t.Fatalf("no passkey button: %s", page.text)
	}
	asked := b.send(login, url.Values{"action": {"passkey_begin"}})
	question := asked.json(t)
	options, _ = question["options"].(map[string]any)
	device.Origin = issuer
	form := url.Values{"action": {"passkey"}, "challenge_id": {question["challenge_id"].(string)}, "credential": {string(device.Assert(options))}}
	codeOf(t, b.send(b.send(login, form).location(t).String(), nil), shop)

	// A second factor after the password.
	enrolled := c.do("POST", "/v1/me:enrollTotp", me, `{"password":"`+password+`"}`)
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(enrolled.body["secret"].(string))
	if err != nil {
		t.Fatal(err)
	}
	c.do("POST", "/v1/me:confirmTotp", me, `{"code":"`+factortest.Code(secret, time.Now().Add(-30*time.Second))+`"}`)
	b = newBrowser(h)
	login = b.send(shop.authorize(), nil).location(t).String()
	waiting := b.send(login, passwordForm("ada@example.test", password))
	challenge = challengeOn(t, waiting)
	if len(b.cookies) != 0 {
		t.Fatalf("signed on before the second factor: %v", slices.Collect(maps.Keys(b.cookies)))
	}
	second := url.Values{"action": {"factor"}, "challenge_id": {challenge}, "code": {factortest.Code(secret, time.Now())}}
	codeOf(t, b.send(b.send(login, second).location(t).String(), nil), shop)
	// The sign-in is over: only starting again helps.
	if r := b.send(login, second); r.status != http.StatusUnauthorized || !strings.Contains(r.text, `value="password"`) {
		t.Fatalf("a finished sign-in: %d %s", r.status, r.text)
	}
}
