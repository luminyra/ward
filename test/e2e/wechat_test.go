//go:build integration

package e2e

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/luminyra/ward/internal/adapter/wechat/wechattest"
)

// The WeChat apps of the fake: a website app and an Official Account bound
// to one Open Platform account, which gives unionids.
const (
	openApp = "wx0000000000open1"
	mpApp   = "wx00000000000mp01"
)

// inWeChat is a User-Agent of WeChat's own browser.
const inWeChat = "Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15 Mobile/15E148 MicroMessenger/8.0.50"

func startWeChat(t *testing.T) (*harness, *wechattest.Fake) {
	t.Helper()
	fake := wechattest.New(map[string]wechattest.App{
		openApp: {Secret: "open-secret", Platform: "acme"}, mpApp: {Secret: "mp-secret", Platform: "acme"},
	})
	server := httptest.NewServer(fake.Handler())
	t.Cleanup(server.Close)
	h := start(t, "[wechat]\nopen_url = \""+server.URL+"\"\napi_url = \""+server.URL+"\"\ntimeout = \"2s\"")
	return h, fake
}

func setWeChat(t *testing.T, h *harness, a oidcClient, signUp bool) {
	t.Helper()
	setProvider(t, h, a, asJSON(t, map[string]any{
		"provider": map[string]any{"id": "wechat", "name": "WeChat", "kind": "wechat", "wechat": map[string]any{
			"openAppId": openApp, "mpAppId": mpApp, "signUp": signUp,
		}},
		"wechatOpenSecret": "open-secret", "wechatMpSecret": "mp-secret",
	}))
}

// scan is the person agreeing at WeChat, where the login page sent the
// browser: it returns the callback to ward.
func scan(t *testing.T, fake *wechattest.Fake, to *url.URL, p wechattest.Person) string {
	t.Helper()
	answer, redirect, err := fake.Authorize(to.String(), p)
	if err != nil {
		t.Fatalf("%s: %v", to, err)
	}
	if redirect != issuer+"/oauth2/callback" {
		t.Fatalf("back to %s", redirect)
	}
	return callback(answer)
}

func TestSignInWithWeChat(t *testing.T) {
	t.Parallel()
	h, fake := startWeChat(t)
	shop := newClient(t, h, "Shop", "")
	setWeChat(t, h, shop, true)
	shown := h.c.do("GET", "/v1/apps/"+shop.id, admin(), "")
	if listed := asJSON(t, shown.body); !strings.Contains(listed, `"kind":"wechat"`) || strings.Contains(listed, "open-secret") ||
		strings.Contains(listed, "mp-secret") || !strings.Contains(listed, `"mpAppId":"`+mpApp+`"`) {
		t.Fatalf("the app's providers: %s", listed)
	}
	ada := wechattest.Person{User: "ada", Nickname: "Ada"}

	// On a computer: the website app's QR code. WeChat names no address, so
	// the page offers a new account, or to connect one.
	b := newBrowser(h)
	login := b.send(shop.authorize(), nil).location(t).String()
	b.send(login, nil).shows(t, http.StatusOK, "Continue with WeChat")
	to := b.away(t, login, "wechat")
	if to.Path != "/connect/qrconnect" || to.Query().Get("scope") != "snsapi_login" || to.Query().Get("appid") != openApp || to.Fragment != "wechat_redirect" {
		t.Fatalf("sent to %s", to)
	}
	back := scan(t, fake, to, ada)
	newBrowser(h).send(back, nil).shows(t, http.StatusBadRequest, "started elsewhere")
	held := b.send(back, nil).location(t).String()
	b.send(held, nil).shows(t, http.StatusOK, "Your WeChat account is not connected here yet.", "Create a new account with WeChat")
	made := b.send(held, url.Values{"action": {"sign_up_held"}}).location(t).String()
	claims := idClaims(t, h, shop, codeOf(t, b.send(made, nil), shop))
	username, _ := claims["preferred_username"].(string)
	if !strings.HasPrefix(username, "wx_") || claims["name"] != "Ada" || claims["email"] != nil {
		t.Fatalf("claims: %v", claims)
	}
	b.send(held, url.Values{"action": {"sign_up_held"}}).shows(t, http.StatusBadRequest)

	// Inside WeChat: the Official Account, to the same account by the
	// unionid.
	phone := newBrowser(h)
	phone.agent = inWeChat
	login = phone.send(shop.authorize(), nil).location(t).String()
	phone.send(login, nil).shows(t, http.StatusOK, "Continue with WeChat")
	to = phone.away(t, login, "wechat")
	if to.Path != "/connect/oauth2/authorize" || to.Query().Get("scope") != "snsapi_userinfo" || to.Query().Get("appid") != mpApp {
		t.Fatalf("sent to %s", to)
	}
	again := phone.send(scan(t, fake, to, ada), nil).location(t).String()
	if got := idClaims(t, h, shop, codeOf(t, phone.send(again, nil), shop)); got["sub"] != claims["sub"] {
		t.Fatalf("in WeChat: %v, not %v", got["sub"], claims["sub"])
	}

	// The backend reads the openids, for WeChat Pay.
	key := h.c.do("POST", "/v1/apps/"+shop.id+"/secretKeys", admin(), "{}")
	secret, _ := key.body["secret"].(string)
	read := h.c.do("GET", "/v1/users/"+claims["sub"].(string)+"/identities", map[string]string{"Authorization": "Bearer " + secret}, "")
	identities, _ := read.body["identities"].([]any)
	if read.status != http.StatusOK || len(identities) != 1 {
		t.Fatalf("identities: %d %v", read.status, read.body)
	}
	linked, _ := identities[0].(map[string]any)
	openIDs, _ := linked["openIds"].(map[string]any)
	if linked["unionId"] != wechattest.UnionID("acme", "ada") || openIDs[openApp] != wechattest.OpenID(openApp, "ada") ||
		openIDs[mpApp] != wechattest.OpenID(mpApp, "ada") || linked["provider"] != "wechat" {
		t.Fatalf("identity: %v", linked)
	}
	if r := h.c.do("GET", "/v1/users/"+claims["sub"].(string)+"/identities", nil, ""); r.status == http.StatusOK {
		t.Fatal("read without a key")
	}

	// Someone with an account connects their WeChat once, by signing in.
	registerVerified(t, h, shop, "grace@example.test")
	b = newBrowser(h)
	login = b.send(shop.authorize(), nil).location(t).String()
	held = b.send(scan(t, fake, b.away(t, login, "wechat"), wechattest.Person{User: "grace"}), nil).location(t).String()
	asked := b.send(held, passwordForm("grace@example.test", password))
	asked.shows(t, http.StatusOK, "grace@example.test")
	form := yes(t, asked, "link_held")
	form.Set("provider", "wechat")
	graceID := idClaims(t, h, shop, codeOf(t, b.send(b.send(held, form).location(t).String(), nil), shop))["sub"]
	b = newBrowser(h)
	direct := b.send(scan(t, fake, b.away(t, login, "wechat"), wechattest.Person{User: "grace"}), nil).location(t).String()
	if got := idClaims(t, h, shop, codeOf(t, b.send(direct, nil), shop))["sub"]; got != graceID {
		t.Fatalf("connected: %v, not %v", got, graceID)
	}

	// A WeChat already connected to another account is not connected again.
	b = newBrowser(h)
	connect := shop.authorize("link", "wechat")
	login = b.send(connect, nil).location(t).String()
	back2 := b.send(login, passwordForm("grace@example.test", password)).location(t).String()
	asked = b.send(back2, nil)
	asked.shows(t, http.StatusOK, "Connect a WeChat account to grace@example.test?")
	confirm := issuer + "/oauth2/login?" + strings.SplitN(back2, "?", 2)[1]
	agreed := yes(t, asked, "connect")
	agreed.Set("provider", "wechat")
	b.send(scan(t, fake, b.send(confirm, agreed).location(t), ada), nil).
		shows(t, http.StatusOK, "Signed in, but not connected", "already connected to another user")

	// WeChat failing, or the user turning back.
	b = newBrowser(h)
	login = b.send(shop.authorize(), nil).location(t).String()
	fake.FailNext(-1)
	b.send(scan(t, fake, b.away(t, login, "wechat"), ada), nil).shows(t, http.StatusServiceUnavailable, "cannot be reached")
	fake.FailNext(40029)
	b.send(scan(t, fake, b.away(t, login, "wechat"), ada), nil).shows(t, http.StatusBadRequest, "did not confirm who you are")
	to = b.away(t, login, "wechat")
	b.send(callback(url.Values{"state": {to.Query().Get("state")}}), nil).shows(t, http.StatusBadRequest, "The sign-in was not completed.")
	if logs := h.logRecords(t, func(r map[string]any) bool {
		return r["msg"] == "sign-in with a provider failed" && strings.Contains(asJSON(t, r["error"]), "errcode 40029")
	}); len(logs) != 1 {
		t.Fatalf("logged %v", logs)
	}
	h.secretsStayOutOfLogs(t, "open-secret", "mp-secret")
}

// Users moved from another system keep the WeChat they signed in with
// there.
func TestImportWeChatUsers(t *testing.T) {
	t.Parallel()
	h, fake := startWeChat(t)
	shop := newClient(t, h, "Shop", "")
	setWeChat(t, h, shop, false)
	created := h.c.do("POST", "/v1/apps/"+shop.id+"/users", admin(), asJSON(t, map[string]any{
		"username": "zoe", "displayName": "Zoe",
		"identities": []any{map[string]any{"provider": "wechat", "unionId": wechattest.UnionID("acme", "zoe")}},
	}))
	zoe, _ := created.body["userId"].(string)
	if created.status != http.StatusOK || zoe == "" {
		t.Fatalf("create: %d %v", created.status, created.body)
	}
	// One kept only by an openid, as an Official Account knew them.
	created = h.c.do("POST", "/v1/apps/"+shop.id+"/users", admin(), `{"email":"yan@example.test","emailVerified":true}`)
	yan, _ := created.body["userId"].(string)
	imported := h.c.do("POST", "/v1/apps/"+shop.id+"/users/"+yan+"/identities", admin(), asJSON(t, map[string]any{
		"provider": "wechat", "openIds": map[string]string{mpApp: wechattest.OpenID(mpApp, "yan")},
	}))
	if imported.status != http.StatusOK || imported.body["subject"] != "openid:"+mpApp+":"+wechattest.OpenID(mpApp, "yan") {
		t.Fatalf("import: %d %v", imported.status, imported.body)
	}
	if r := h.c.do("POST", "/v1/apps/"+shop.id+"/users/"+yan+"/identities", admin(),
		`{"provider":"wechat","unionId":"`+wechattest.UnionID("acme", "zoe")+`"}`); r.status != http.StatusConflict {
		t.Fatalf("another's: %d %v", r.status, r.body)
	}
	if r := h.c.do("POST", "/v1/apps/"+shop.id+"/users/"+yan+"/identities", admin(), `{"provider":"nope","subject":"x"}`); r.status != http.StatusBadRequest {
		t.Fatalf("an unknown provider: %d %v", r.status, r.body)
	}

	// One known by an Official Account's openid alone is a stranger to the
	// website app, until a sign-in inside WeChat tells their unionid.
	b := newBrowser(h)
	login := b.send(shop.authorize(), nil).location(t).String()
	b.send(b.send(scan(t, fake, b.away(t, login, "wechat"), wechattest.Person{User: "yan"}), nil).location(t).String(), nil).
		shows(t, http.StatusOK, "Your WeChat account is not connected here yet.")
	for _, user := range []string{"yan", "zoe"} {
		want := map[string]string{"zoe": zoe, "yan": yan}[user]
		for _, agent := range []string{inWeChat, ""} {
			b := newBrowser(h)
			b.agent = agent
			login := b.send(shop.authorize(), nil).location(t).String()
			back := b.send(scan(t, fake, b.away(t, login, "wechat"), wechattest.Person{User: user}), nil).location(t).String()
			if got := idClaims(t, h, shop, codeOf(t, b.send(back, nil), shop))["sub"]; got != want {
				t.Fatalf("%s in %q: %v, not %v", user, agent, got, want)
			}
		}
	}
	listed := h.c.do("GET", "/v1/apps/"+shop.id+"/users/"+yan+"/identities", admin(), "")
	identities, _ := listed.body["identities"].([]any)
	if len(identities) != 1 || !strings.Contains(asJSON(t, identities), `"unionId":"`+wechattest.UnionID("acme", "yan")+`"`) ||
		!strings.Contains(asJSON(t, identities), openApp) {
		t.Fatalf("yan gained no unionid: %v", listed.body)
	}

	// Without sign_up, one whom no account knows is only asked to connect.
	b = newBrowser(h)
	login = b.send(shop.authorize(), nil).location(t).String()
	held := b.send(scan(t, fake, b.away(t, login, "wechat"), wechattest.Person{User: "new"}), nil).location(t).String()
	page := b.send(held, nil)
	page.shows(t, http.StatusOK, "Your WeChat account is not connected here yet.")
	if strings.Contains(page.text, "Create a new account with WeChat") {
		t.Fatal("offered an account")
	}
	b.send(held, url.Values{"action": {"sign_up_held"}}).shows(t, http.StatusBadRequest)
}
