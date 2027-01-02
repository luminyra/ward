//go:build integration

package e2e

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/port/rpc"
)

const (
	upstreamClient = "ward-at-upstream"
	upstreamSecret = "a secret, with spaces & symbols"
)

// person is someone the upstream knows.
type person struct {
	sub, email, name string
	picture          string
	// verified is what the upstream says of the address, as it says it.
	verified any
}

// upstream is an OpenID Provider that ward signs users in with, in the manner
// of Google or, with a key of the client's, of Apple.
type upstream struct {
	*httptest.Server
	signer *seal.Signer
	// secretOf verifies the secrets Apple's clients sign, and is nil for
	// Google's manner.
	secretOf *seal.Verifier

	mu     sync.Mutex
	grants map[string]upstreamGrant
}

type upstreamGrant struct {
	person
	nonce, challenge string
}

func newUpstream(t *testing.T, clientKey *ecdsa.PublicKey) *upstream {
	t.Helper()
	key, err := seal.GenerateKey("ES256")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	u := &upstream{grants: map[string]upstreamGrant{}}
	mux := http.NewServeMux()
	u.Server = httptest.NewServer(mux)
	t.Cleanup(u.Close)
	if u.signer, err = seal.NewSigner(seal.SignerConfig{Issuer: u.URL, Keys: ring}); err != nil {
		t.Fatal(err)
	}
	if clientKey != nil {
		u.secretOf, err = seal.NewVerifier(seal.VerifierConfig{
			Issuer: "TEAM", Audience: []string{u.URL}, Keys: seal.StaticKeys(map[string]any{"KEY": clientKey}),
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		document := map[string]any{
			"issuer": u.URL, "authorization_endpoint": u.URL + "/auth?tenant=1", "token_endpoint": u.URL + "/token",
			"jwks_uri": u.URL + "/jwks", "scopes_supported": []string{"openid", "email", "profile", "offline_access"},
		}
		if u.secretOf == nil {
			document["prompt_values_supported"] = []string{"login", "select_account"}
		} else {
			document["scopes_supported"] = []string{"openid", "email", "name"}
			document["token_endpoint_auth_methods_supported"] = []string{"client_secret_post"}
		}
		writeAnswer(w, document)
	})
	mux.Handle("GET /jwks", ring.Handler(0))
	mux.HandleFunc("POST /token", u.token)
	return u
}

func writeAnswer(w http.ResponseWriter, body map[string]any) {
	_ = json.NewEncoder(w).Encode(body) //nolint:errchkjson // Plain values.
}

// asJSON is a request body.
func asJSON(t *testing.T, body any) string {
	t.Helper()
	encoded, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(encoded)
}

func (u *upstream) token(w http.ResponseWriter, r *http.Request) {
	id, secret, basic := r.BasicAuth()
	if basic {
		id, _ = url.QueryUnescape(id)
		secret, _ = url.QueryUnescape(secret)
	}
	authenticated := basic && id == upstreamClient && secret == upstreamSecret
	if u.secretOf != nil {
		claims, err := u.secretOf.Verify(r.Context(), r.PostFormValue("client_secret"))
		authenticated = !basic && err == nil && claims.Subject == upstreamClient && r.PostFormValue("client_id") == upstreamClient
	}
	u.mu.Lock()
	grant, ok := u.grants[r.PostFormValue("code")]
	delete(u.grants, r.PostFormValue("code"))
	u.mu.Unlock()
	challenge := sha256.Sum256([]byte(r.PostFormValue("code_verifier")))
	if !authenticated || !ok || grant.challenge != base64.RawURLEncoding.EncodeToString(challenge[:]) ||
		r.PostFormValue("redirect_uri") != issuer+"/oauth2/callback" || r.PostFormValue("grant_type") != "authorization_code" {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"invalid_grant"}`))
		return
	}
	extra := map[string]any{"nonce": grant.nonce, "email": grant.email, "name": grant.name}
	if grant.picture != "" {
		extra["picture"] = grant.picture
	}
	if grant.verified != nil {
		extra["email_verified"] = grant.verified
	}
	signed, err := u.signer.Sign(r.Context(), seal.Token{Subject: grant.sub, Audience: []string{upstreamClient}, Extra: extra})
	if err != nil {
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	writeAnswer(w, map[string]any{"id_token": signed, "access_token": "unused", "token_type": "Bearer"})
}

// consent is the person agreeing at the upstream, which the browser was sent
// to: it returns what the upstream answers.
func (u *upstream) consent(t *testing.T, to *url.URL, p person) url.Values {
	t.Helper()
	q := to.Query()
	scope := "openid email profile"
	if u.secretOf != nil {
		scope = "openid email name"
	}
	if to.Path != "/auth" || q.Get("tenant") != "1" || q.Get("client_id") != upstreamClient || q.Get("response_type") != "code" ||
		q.Get("redirect_uri") != issuer+"/oauth2/callback" || q.Get("scope") != scope || q.Get("state") == "" || q.Get("nonce") == "" ||
		q.Get("code_challenge_method") != "S256" || (q.Get("response_mode") == "form_post") != (u.secretOf != nil) {
		t.Fatalf("asked the upstream: %s", to)
	}
	code := rand.Text()
	u.mu.Lock()
	defer u.mu.Unlock()
	u.grants[code] = upstreamGrant{person: p, nonce: q.Get("nonce"), challenge: q.Get("code_challenge")}
	return url.Values{"code": {code}, "state": {q.Get("state")}}
}

func callback(answer url.Values) string { return "/oauth2/callback?" + answer.Encode() }

// away presses the provider's button on the page at login, and returns where
// the browser is sent.
func (b *browser) away(t *testing.T, login, provider string) *url.URL {
	t.Helper()
	return b.send(login, url.Values{"action": {"provider"}, "provider": {provider}}).location(t)
}

var (
	asksFor = regexp.MustCompile(`name="user" value="([^"]+)"`)
	marked  = regexp.MustCompile(`name="held" value="([^"]+)"`)
)

// yes is the form that agrees to the question of the page with the action.
func yes(t *testing.T, asked pageResponse, action string) url.Values {
	t.Helper()
	found := asksFor.FindStringSubmatch(asked.text)
	if asked.status != http.StatusOK || found == nil {
		t.Fatalf("no question: %d %s", asked.status, asked.text)
	}
	form := url.Values{"action": {action}, "user": {found[1]}, "provider": {"google"}}
	if held := marked.FindStringSubmatch(asked.text); held != nil {
		form.Set("held", held[1])
	}
	return form
}

// idClaims trades a code of the app's for the claims of its ID token.
func idClaims(t *testing.T, h *harness, a oidcClient, code string) map[string]any {
	t.Helper()
	granted := newBrowser(h).send("/oauth2/token", a.exchange(code), "Origin", appOrigin).json(t)
	idToken, _ := granted["id_token"].(string)
	return claimsOf(t, idToken)
}

func setProvider(t *testing.T, h *harness, a oidcClient, body string) {
	t.Helper()
	r := h.c.do("POST", "/v1/apps/"+a.id+":setIdentityProvider", admin(), body)
	if r.status != http.StatusOK {
		t.Fatalf("set the provider: %d %v", r.status, r.body)
	}
}

func google(t *testing.T, u *upstream) string {
	t.Helper()
	return asJSON(t, map[string]any{
		"provider":     map[string]string{"id": "google", "name": "Google", "issuer": u.URL, "clientId": upstreamClient},
		"clientSecret": upstreamSecret,
	})
}

func TestSignInWithAProvider(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	u := newUpstream(t, nil)
	shop := newClient(t, h, "Shop", "")
	setProvider(t, h, shop, google(t, u))
	shown := c.do("GET", "/v1/apps/"+shop.id, admin(), "")
	if listed := asJSON(t, shown.body); !strings.Contains(listed, `"id":"google"`) || strings.Contains(listed, upstreamSecret) {
		t.Fatalf("the app's providers: %d %s", shown.status, listed)
	}

	// Someone ward has not seen gets an account of their verified address.
	ada := person{sub: "g-ada", email: "ada@example.test", name: "Ada Lovelace", verified: true}
	b := newBrowser(h)
	login := b.send(shop.authorize(), nil).location(t).String()
	b.send(login, nil).shows(t, http.StatusOK, "Continue with Google")
	answer := u.consent(t, b.away(t, login, "google"), ada)
	// Another browser cannot finish it, and it stays this one's.
	newBrowser(h).send(callback(answer), nil).shows(t, http.StatusBadRequest, "started elsewhere")
	back := b.send(callback(answer), nil).location(t).String()
	claims := idClaims(t, h, shop, codeOf(t, b.send(back, nil), shop))
	if claims["email"] != "ada@example.test" || claims["email_verified"] != true || claims["name"] != "Ada Lovelace" {
		t.Fatalf("claims: %v", claims)
	}
	b.send(callback(answer), nil).shows(t, http.StatusBadRequest, "took too long")

	// And the same account the next time, whatever the address has become.
	ada.email = "countess@example.test"
	b = newBrowser(h)
	again := b.send(callback(u.consent(t, b.away(t, login, "google"), ada)), nil).location(t).String()
	if got := idClaims(t, h, shop, codeOf(t, b.send(again, nil), shop)); got["sub"] != claims["sub"] || got["email"] != "ada@example.test" {
		t.Fatalf("the next time: %v", got)
	}

	// Turning back at the upstream, or an answer it will not honor.
	b = newBrowser(h)
	to := b.away(t, login, "google")
	b.send(callback(url.Values{"state": {to.Query().Get("state")}, "error": {"access_denied"}}), nil).
		shows(t, http.StatusBadRequest, "The sign-in was not completed.", "Continue with Google")
	to = b.away(t, login, "google")
	b.send(callback(url.Values{"state": {to.Query().Get("state")}, "code": {"made-up"}}), nil).
		shows(t, http.StatusBadRequest, "did not confirm who you are")
	b.send(login, url.Values{"action": {"provider"}, "provider": {"nope"}}).shows(t, http.StatusNotFound, "does not sign in with this provider")

	// An account that has the address is not given to the upstream's word for
	// it: its owner signs in to it once.
	registerVerified(t, h, shop, "grace@example.test")
	grace := person{sub: "g-grace", email: "grace@example.test", verified: "true"}
	b = newBrowser(h)
	held := b.send(callback(u.consent(t, b.away(t, login, "google"), grace)), nil).location(t).String()
	prompt := b.send(held, nil)
	prompt.shows(t, http.StatusOK, "Your Google account (grace@example.test) is not connected here yet.", `value="grace@example.test"`, "Not now")
	if strings.Contains(prompt.text, "Continue with Google") {
		t.Fatal("the upstream that waits is offered again")
	}
	asked := b.send(held, passwordForm("grace@example.test", password))
	asked.shows(t, http.StatusOK, "Connect your Google account (grace@example.test) to grace@example.test?", "Not now")
	connected := b.send(held, yes(t, asked, "link_held")).location(t).String()
	graceID := idClaims(t, h, shop, codeOf(t, b.send(connected, nil), shop))["sub"]
	h.waitMail(t, "grace@example.test", "Another sign-in was connected to your Shop account")
	b = newBrowser(h)
	direct := b.send(callback(u.consent(t, b.away(t, login, "google"), grace)), nil).location(t).String()
	if got := idClaims(t, h, shop, codeOf(t, b.send(direct, nil), shop)); got["sub"] != graceID {
		t.Fatalf("connected: %v", got)
	}

	// The account lists and removes it, after which it waits to be connected
	// again, or is turned down.
	in := c.do("POST", "/v1/sessions:login", map[string]string{rpc.AppHeader: shop.id},
		`{"identifier":"grace@example.test","password":"`+password+`"}`)
	access, _ := in.body["accessToken"].(string)
	me := map[string]string{rpc.AppHeader: shop.id, "Authorization": "Bearer " + access}
	listed := c.do("GET", "/v1/me/identities", me, "")
	identities, _ := listed.body["identities"].([]any)
	if len(identities) != 1 {
		t.Fatalf("identities: %d %v", listed.status, listed.body)
	}
	linked, _ := identities[0].(map[string]any)
	if linked["provider"] != "google" || linked["email"] != "grace@example.test" || linked["issuer"] != u.URL {
		t.Fatalf("identity: %v", linked)
	}
	remove := "/v1/me/identities/" + linked["identityId"].(string) + ":delete"
	if r := c.do("POST", remove, me, `{"password":"wrong password here"}`); r.status == http.StatusOK {
		t.Fatalf("removed on a wrong password: %v", r.body)
	}
	if r := c.do("POST", remove, me, `{"password":"`+password+`"}`); r.status != http.StatusOK {
		t.Fatalf("remove: %d %v", r.status, r.body)
	}
	h.waitMail(t, "grace@example.test", "A sign-in was disconnected from your Shop account")
	if r := c.do("POST", remove, me, `{"password":"`+password+`"}`); r.status != http.StatusNotFound {
		t.Fatalf("remove again: %d %v", r.status, r.body)
	}
	b = newBrowser(h)
	held = b.send(callback(u.consent(t, b.away(t, login, "google"), grace)), nil).location(t).String()
	b.send(held, url.Values{"action": {"not_now"}}).location(t)
	if r := b.send(held, nil); strings.Contains(r.text, "is not connected here yet") {
		t.Fatalf("declined: %s", r.text)
	}
	codeOf(t, b.send(b.send(held, passwordForm("grace@example.test", password)).location(t).String(), nil), shop)
	declined := c.do("GET", "/v1/me/identities", me, "")
	if left, _ := declined.body["identities"].([]any); declined.status != http.StatusOK || len(left) != 0 {
		t.Fatalf("connected after declining: %d %v", declined.status, declined.body)
	}

	// Whoever signs in where an identity waits is asked before it is theirs, and
	// another's no forgets it.
	registerVerified(t, h, shop, "heidi@example.test")
	b = newBrowser(h)
	held = b.send(callback(u.consent(t, b.away(t, login, "google"), person{sub: "g-left-behind"})), nil).location(t).String()
	asked = b.send(held, passwordForm("heidi@example.test", password))
	asked.shows(t, http.StatusOK, "gives no name or address", "to heidi@example.test,")
	codeOf(t, b.send(b.send(held, yes(t, asked, "skip_link")).location(t).String(), nil), shop)
	b = newBrowser(h)
	if to := b.send(callback(u.consent(t, b.away(t, login, "google"), person{sub: "g-left-behind"})), nil).location(t); !strings.Contains(to.Path, "/oauth2/login") {
		t.Fatalf("connected without a yes: %s", to)
	}

	// Two tabs do not undo each other's trips to the upstream.
	b = newBrowser(h)
	first := b.away(t, login, "google")
	second := b.away(t, login, "google")
	for _, to := range []*url.URL{first, second} {
		b.send(callback(u.consent(t, to, ada)), nil).location(t)
	}

	// An address the upstream does not vouch for makes no account.
	b = newBrowser(h)
	mallory := person{sub: "g-mallory", email: "mallory@example.test"}
	held = b.send(callback(u.consent(t, b.away(t, login, "google"), mallory)), nil).location(t).String()
	b.send(held, nil).shows(t, http.StatusOK, "Your Google account (mallory@example.test) is not connected here yet.")
	// Signing up, the prompt comes along.
	b.send(linkOn(t, b.send(held, nil), "/oauth2/signup"), nil).shows(t, http.StatusOK, "Your Google account (mallory@example.test) is not connected here yet.")
}

// Connecting from an app's account settings goes through the authorization
// endpoint, and asks the signed-on user first.
func TestConnectAProvider(t *testing.T) {
	t.Parallel()
	h := start(t)
	u := newUpstream(t, nil)
	shop := newClient(t, h, "Shop", "")
	setProvider(t, h, shop, google(t, u))
	registerVerified(t, h, shop, "ada@example.test")
	registerVerified(t, h, shop, "grace@example.test")
	work := person{sub: "g-work", email: "ada@work.test", verified: true}

	b := newBrowser(h)
	connect := shop.authorize("link", "google")
	login := b.send(connect, nil).location(t).String()
	back := b.send(login, passwordForm("ada@example.test", password)).location(t).String()
	asked := b.send(back, nil)
	asked.shows(t, http.StatusOK, "Connect a Google account to ada@example.test?", "Cancel")
	confirm := issuer + "/oauth2/login?" + strings.SplitN(back, "?", 2)[1]
	agreed := yes(t, asked, "connect")
	if r := b.send(confirm, agreed, "Origin", "https://evil.test"); r.status != http.StatusForbidden {
		t.Fatalf("another site's yes: %d", r.status)
	}
	next := b.send(callback(u.consent(t, b.send(confirm, agreed).location(t), work)), nil).location(t).String()
	if strings.Contains(next, "link=") {
		t.Fatalf("asked again: %s", next)
	}
	ada := idClaims(t, h, shop, codeOf(t, b.send(next, nil), shop))["sub"]
	signedIn := newBrowser(h)
	plain := signedIn.send(shop.authorize(), nil).location(t).String()
	to := signedIn.send(callback(u.consent(t, signedIn.away(t, plain, "google"), work)), nil).location(t).String()
	if got := idClaims(t, h, shop, codeOf(t, signedIn.send(to, nil), shop))["sub"]; got != ada {
		t.Fatalf("signed in as %v, not %v", got, ada)
	}

	// Another account cannot take it, and goes on to the app all the same.
	b = newBrowser(h)
	login = b.send(connect, nil).location(t).String()
	back = b.send(login, passwordForm("grace@example.test", password)).location(t).String()
	asked = b.send(back, nil)
	asked.shows(t, http.StatusOK, "grace@example.test")
	confirm = issuer + "/oauth2/login?" + strings.SplitN(back, "?", 2)[1]
	// A yes to the question of another account's is asked again.
	if to := b.send(confirm, agreed).location(t); to.Path != "/oauth2/authorize" {
		t.Fatalf("connected an account other than the one asked about: %s", to)
	}
	refused := b.send(callback(u.consent(t, b.send(confirm, yes(t, asked, "connect")).location(t), work)), nil)
	refused.shows(t, http.StatusOK, "Signed in, but not connected", "already connected to another user", "Continue")
	codeOf(t, b.send(linkOn(t, refused, "/oauth2/authorize"), nil), shop)

	// Signed out meanwhile, a yes starts over.
	newBrowser(h).send(confirm, agreed).location(t)

	// Without a sign-on the login page asks for one first. It offers no new
	// account, which would be another's, and the provider only to sign in to an
	// account that has it.
	b = newBrowser(h)
	login = b.send(connect, nil).location(t).String()
	page := b.send(login, nil)
	page.shows(t, http.StatusOK, "Sign in first to connect your Google account.")
	page.shows(t, http.StatusOK, "Continue with Google")
	if strings.Contains(page.text, "/oauth2/signup") {
		t.Fatalf("offered: %s", page.text)
	}
	unknown := person{sub: "g-new", email: "new@example.test", verified: true}
	b.send(callback(u.consent(t, b.away(t, login, "google"), unknown)), nil).shows(t, http.StatusBadRequest, "No account here is connected to that Google account.")
	b.send(strings.Replace(login, "/oauth2/login", "/oauth2/signup", 1), nil).shows(t, http.StatusBadRequest, "This link is not valid.")
	// Nor does another provider make one there.
	setProvider(t, h, shop, asJSON(t, map[string]any{
		"provider":     map[string]string{"id": "other", "name": "Other", "issuer": u.URL, "clientId": upstreamClient},
		"clientSecret": upstreamSecret,
	}))
	stranger := person{sub: "o-new", email: "new@example.test", verified: true}
	b.send(callback(u.consent(t, b.away(t, login, "other"), stranger)), nil).shows(t, http.StatusBadRequest, "No account here is connected to that Other account.")

	// An ID token says which account is to be connected, after the sign-in too.
	b = newBrowser(h)
	plain = b.send(shop.authorize(), nil).location(t).String()
	adaCode := codeOf(t, b.send(b.send(plain, passwordForm("ada@example.test", password)).location(t).String(), nil), shop)
	hint, _ := b.send("/oauth2/token", shop.exchange(adaCode), "Origin", appOrigin).json(t)["id_token"].(string)
	b = newBrowser(h)
	login = b.send(shop.authorize("link", "google", "id_token_hint", hint), nil).location(t).String()
	back = b.send(login, passwordForm("grace@example.test", password)).location(t).String()
	if to := b.send(back, nil).location(t); to.Path != "/oauth2/login" {
		t.Fatalf("asked about another account than the hint's: %s", to)
	}
	// Only a provider of the app's is asked about.
	if r := b.send(shop.authorize("link", "nope"), nil).location(t); r.Query().Get("error") != "invalid_request" {
		t.Fatalf("an unknown provider: %s", r)
	}

	// An account whose address is not proven takes no further way in.
	h.c.do("POST", "/v1/users:register", map[string]string{rpc.AppHeader: shop.id},
		`{"email":"eve@example.test","password":"`+password+`"}`)
	b = newBrowser(h)
	login = b.send(shop.authorize(), nil).location(t).String()
	held := b.send(callback(u.consent(t, b.away(t, login, "google"), person{sub: "g-eve"})), nil).location(t).String()
	b.send(held, nil).shows(t, http.StatusOK, "Your Google account is not connected here yet.")
	asked = b.send(held, passwordForm("eve@example.test", password))
	b.send(held, yes(t, asked, "link_held")).shows(t, http.StatusOK, "Signed in, but not connected", "Continue")

	// A provider taken away signs no one in.
	removed := h.c.do("POST", "/v1/apps/"+shop.id+":removeIdentityProvider", admin(), `{"providerId":"google"}`)
	if left, _ := removed.body["identityProviders"].([]any); removed.status != http.StatusOK || len(left) != 1 {
		t.Fatalf("remove: %d %v", removed.status, removed.body)
	}
	fresh := newBrowser(h)
	if r := fresh.send(login, nil); strings.Contains(r.text, "Continue with Google") {
		t.Fatal("a removed provider is offered")
	}
}

// Sign in with Apple posts its answer from its own site, takes a signed client
// secret, and tells the person's name only in the post.
func TestSignInWithASignedSecret(t *testing.T) {
	t.Parallel()
	h := start(t)
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	u := newUpstream(t, &key.PublicKey)
	shop := newClient(t, h, "Shop", "")
	body := asJSON(t, map[string]any{
		"provider": map[string]string{"id": "apple", "name": "Apple", "issuer": u.URL, "clientId": upstreamClient},
		"teamId":   "TEAM", "keyId": "KEY",
		"privateKey": string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
	})
	setProvider(t, h, shop, body)

	b := newBrowser(h)
	login := b.send(shop.authorize(), nil).location(t).String()
	answer := u.consent(t, b.away(t, login, "apple"), person{sub: "a-ada", email: "ada@privaterelay.test", verified: "true"})
	answer.Set("user", `{"name":{"firstName":"Ada","lastName":"Lovelace"}}`)
	// The post comes from the provider's site, without the browser's Lax
	// cookies.
	cookies := b.cookies
	b.cookies = map[string]string{}
	again := b.send("/oauth2/callback", answer, "Origin", u.URL).location(t).String()
	b.cookies = cookies
	back := b.send(again, nil).location(t).String()
	claims := idClaims(t, h, shop, codeOf(t, b.send(back, nil), shop))
	if claims["email"] != "ada@privaterelay.test" || claims["name"] != "Ada Lovelace" {
		t.Fatalf("claims: %v", claims)
	}
}

// registerVerified signs up an account of the address and proves it.
func registerVerified(t *testing.T, h *harness, a oidcClient, email string) {
	t.Helper()
	r := h.c.do("POST", "/v1/users:register", map[string]string{rpc.AppHeader: a.id},
		`{"email":"`+email+`","password":"`+password+`"}`)
	if r.status != http.StatusOK {
		t.Fatalf("register: %d %v", r.status, r.body)
	}
	verify := issuer + "/oauth2/verify-email"
	token := linkToken(t, h.waitMail(t, email, "Confirm your email address for Shop"), verify)
	newBrowser(h).send(verify+"?client_id="+a.id, url.Values{"token": {token}, "password": {password}}).shows(t, http.StatusOK, "Your email address is verified.")
}

// What connecting asks of a user who is signed on, or about to be.
func TestConnectingAProviderCarefully(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	u := newUpstream(t, nil)
	shop := newClient(t, h, "Shop", "")
	c.do("POST", "/v1/apps/"+shop.id+":setSignIn", admin(), `{"methods":["password","code"]}`)
	setProvider(t, h, shop, google(t, u))
	registerVerified(t, h, shop, "ada@example.test")
	registerVerified(t, h, shop, "grace@example.test")
	connect := shop.authorize("link", "google")

	// The provider is asked to sign its user in again, not to go by its own
	// session, when connecting; a plain sign-in only to let them choose.
	b := newBrowser(h)
	login := b.send(shop.authorize(), nil).location(t).String()
	if got := b.away(t, login, "google").Query().Get("prompt"); got != "select_account" {
		t.Errorf("signing in: prompt=%q", got)
	}
	linked := b.send(connect, nil).location(t).String()
	back := b.send(linked, passwordForm("ada@example.test", password)).location(t).String()
	confirm := issuer + "/oauth2/login?" + strings.SplitN(back, "?", 2)[1]
	to := b.send(confirm, yes(t, b.send(back, nil), "connect")).location(t)
	if got := to.Query().Get("prompt"); got != "login" {
		t.Errorf("connecting: prompt=%q", got)
	}

	// A code makes no account on the way either.
	b = newBrowser(h)
	login = b.send(connect, nil).location(t).String()
	sent := b.send(login, url.Values{"action": {"send_code"}, "identifier": {"typo@example.test"}})
	code := digits.FindString(h.waitMail(t, "typo@example.test", "Your Shop code").Text)
	b.send(login, url.Values{"action": {"code"}, "challenge_id": {challengeOn(t, sent)}, "identifier": {"typo@example.test"}, "code": {code}}).
		shows(t, http.StatusBadRequest, "No account here uses typo@example.test.")
	if r := c.do("GET", "/v1/apps/"+shop.id+"/users?identifier=typo@example.test", admin(), ""); strings.Contains(asJSON(t, r.body), "typo@") {
		t.Fatalf("made an account: %v", r.body)
	}

	// The yes is to the identity the question showed: another that has taken
	// its place since is asked about anew, and one that is gone is not
	// connected in silence.
	b = newBrowser(h)
	login = b.send(shop.authorize(), nil).location(t).String()
	held := b.send(callback(u.consent(t, b.away(t, login, "google"), person{sub: "g-first", name: "First", verified: true})), nil).location(t).String()
	first := b.send(held, passwordForm("ada@example.test", password))
	first.shows(t, http.StatusOK, "Connect the Google account of First to ada@example.test?")
	second := person{sub: "g-second", email: "second@example.test"}
	b.send(callback(u.consent(t, b.away(t, login, "google"), second)), nil).location(t)
	asked := b.send(held, yes(t, first, "link_held"))
	asked.shows(t, http.StatusOK, "second@example.test, an address that Google has not verified")
	b.send(held, yes(t, asked, "skip_link")).location(t)
	b.send(held, yes(t, asked, "link_held")).shows(t, http.StatusOK, "expired or was already answered", "Continue")
	b = newBrowser(h)
	held = b.send(callback(u.consent(t, b.away(t, login, "google"), person{sub: "g-bare"})), nil).location(t).String()
	b.send(held, passwordForm("ada@example.test", password)).shows(t, http.StatusOK, "gives no name or address")

	// A hint of another user holds nobody back from signing in to their own.
	b = newBrowser(h)
	login = b.send(shop.authorize(), nil).location(t).String()
	adaCode := codeOf(t, b.send(b.send(login, passwordForm("ada@example.test", password)).location(t).String(), nil), shop)
	hint, _ := b.send("/oauth2/token", shop.exchange(adaCode), "Origin", appOrigin).json(t)["id_token"].(string)
	b = newBrowser(h)
	login = b.send(shop.authorize("id_token_hint", hint), nil).location(t).String()
	held = b.send(callback(u.consent(t, b.away(t, login, "google"), person{sub: "g-hinted"})), nil).location(t).String()
	asked = b.send(held, passwordForm("grace@example.test", password))
	codeOf(t, b.send(b.send(held, yes(t, asked, "skip_link")).location(t).String(), nil), shop)

	// An account that has no way in but the provider signs in with it again to
	// connect another of its accounts.
	nora := person{sub: "g-nora", email: "nora@example.test", verified: true}
	b = newBrowser(h)
	login = b.send(shop.authorize(), nil).location(t).String()
	codeOf(t, b.send(b.send(callback(u.consent(t, b.away(t, login, "google"), nora)), nil).location(t).String(), nil), shop)
	again := b.send(shop.authorize("link", "google", "prompt", "login"), nil).location(t).String()
	back = b.send(callback(u.consent(t, b.away(t, again, "google"), nora)), nil).location(t).String()
	b.send(back, nil).shows(t, http.StatusOK, "Connect a Google account to nora@example.test?")
}
