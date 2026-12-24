package wechattest_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/luminyra/ward/internal/adapter/wechat/wechattest"
)

// do sends a request and returns its status, body and Location.
func do(t *testing.T, c *http.Client, method, raw string, form url.Values) (status int, body, location string) {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), method, raw, strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	if form != nil {
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	read, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(read), resp.Header.Get("Location")
}

func get(t *testing.T, c *http.Client, raw string) (int, string) {
	t.Helper()
	status, body, _ := do(t, c, http.MethodGet, raw, nil)
	return status, body
}

func TestFake(t *testing.T) {
	fake := wechattest.New(map[string]wechattest.App{"wxopen": {Secret: "s", Platform: "acme"}, "wxmp": {Secret: "m"}})
	server := httptest.NewServer(fake.Handler())
	t.Cleanup(server.Close)
	noRedirect := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

	authorize := server.URL + "/connect/qrconnect?appid=wxopen&redirect_uri=" + url.QueryEscape("https://auth.example.test/cb") +
		"&response_type=code&scope=snsapi_login&state=st"
	status, page := get(t, noRedirect, authorize)
	if status != http.StatusOK || !strings.Contains(page, "not WeChat") {
		t.Fatalf("the page: %d %s", status, page)
	}
	for name, bad := range map[string]string{
		"an unknown app":   strings.Replace(authorize, "wxopen", "wxnope", 1),
		"another scope":    strings.Replace(authorize, "snsapi_login", "snsapi_base", 1),
		"no code":          strings.Replace(authorize, "response_type=code", "response_type=token", 1),
		"no redirect":      strings.Replace(authorize, "redirect_uri=", "redirect_uri=nope&x=", 1),
		"an mp app's page": strings.Replace(authorize, "qrconnect", "oauth2/authorize", 1),
	} {
		if status, _ := get(t, noRedirect, bad); status != http.StatusBadRequest {
			t.Errorf("%s: %d", name, status)
		}
	}
	if _, _, err := fake.Authorize(authorize, wechattest.Person{User: "ada"}); err == nil {
		t.Error("a URL without its fragment was taken")
	}
	if _, _, err := fake.Authorize("%", wechattest.Person{User: "ada"}); err == nil {
		t.Error("no URL was taken")
	}

	// Agreeing on the page sends the browser back with a code.
	status, _, location := do(t, noRedirect, http.MethodPost, server.URL+"/fake/consent", url.Values{
		"authorization": {strings.TrimPrefix(authorize, server.URL) + "#wechat_redirect"}, "user": {"ada"}, "nickname": {"Ada"}, "picture": {"https://example.test/ada"},
	})
	back, _ := url.Parse(location)
	if status != http.StatusFound || back.Host != "auth.example.test" || back.Query().Get("state") != "st" {
		t.Fatalf("back: %d %s", status, back)
	}
	if status, _, _ := do(t, noRedirect, http.MethodPost, server.URL+"/fake/consent", url.Values{"authorization": {"/nope"}}); status != http.StatusBadRequest {
		t.Fatalf("a bad consent: %d", status)
	}

	api := func(path string, q url.Values) map[string]any {
		t.Helper()
		_, body := get(t, noRedirect, server.URL+path+"?"+q.Encode())
		var out map[string]any
		if err := json.Unmarshal([]byte(body), &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	code := back.Query().Get("code")
	for name, q := range map[string]url.Values{
		"an unknown app": {"appid": {"wxnope"}, "secret": {"s"}, "code": {code}, "grant_type": {"authorization_code"}},
		"a wrong secret": {"appid": {"wxopen"}, "secret": {"x"}, "code": {code}, "grant_type": {"authorization_code"}},
		"another grant":  {"appid": {"wxopen"}, "secret": {"s"}, "code": {code}, "grant_type": {"refresh_token"}},
		"another app's":  {"appid": {"wxmp"}, "secret": {"m"}, "code": {code}, "grant_type": {"authorization_code"}},
		"no code at all": {"appid": {"wxopen"}, "secret": {"s"}, "code": {"nope"}, "grant_type": {"authorization_code"}},
	} {
		if got := api("/sns/oauth2/access_token", q); got["errcode"] == nil {
			t.Errorf("%s: %v", name, got)
		}
	}
	answer, _, err := fake.Authorize(authorize+"#wechat_redirect", wechattest.Person{User: "ada", Nickname: "Ada", Picture: "https://example.test/ada"})
	if err != nil {
		t.Fatal(err)
	}
	token := api("/sns/oauth2/access_token", url.Values{"appid": {"wxopen"}, "secret": {"s"}, "code": {answer.Get("code")}, "grant_type": {"authorization_code"}})
	if token["openid"] != wechattest.OpenID("wxopen", "ada") || token["unionid"] != wechattest.UnionID("acme", "ada") {
		t.Fatalf("token: %v", token)
	}
	access, _ := token["access_token"].(string)
	if got := api("/sns/userinfo", url.Values{"access_token": {"nope"}, "openid": {token["openid"].(string)}}); got["errcode"] == nil {
		t.Errorf("an unknown token: %v", got)
	}
	if got := api("/sns/userinfo", url.Values{"access_token": {access}, "openid": {"nope"}}); got["errcode"] == nil {
		t.Errorf("another openid: %v", got)
	}
	info := api("/sns/userinfo", url.Values{"access_token": {access}, "openid": {token["openid"].(string)}})
	if info["nickname"] != "Ada" || info["headimgurl"] != "https://example.test/ada" || info["unionid"] != token["unionid"] || fake.Calls("/sns/userinfo") != 3 {
		t.Fatalf("userinfo: %v", info)
	}

	// snsapi_base tells only the openid.
	base := server.URL + "/connect/oauth2/authorize?appid=wxmp&redirect_uri=" + url.QueryEscape("https://auth.example.test/cb") +
		"&response_type=code&scope=snsapi_base&state=st#wechat_redirect"
	answer, _, err = fake.Authorize(base, wechattest.Person{User: "ada"})
	if err != nil {
		t.Fatal(err)
	}
	token = api("/sns/oauth2/access_token", url.Values{"appid": {"wxmp"}, "secret": {"m"}, "code": {answer.Get("code")}, "grant_type": {"authorization_code"}})
	if got := api("/sns/userinfo", url.Values{"access_token": {token["access_token"].(string)}, "openid": {token["openid"].(string)}}); got["errcode"] != float64(48001) {
		t.Fatalf("userinfo of snsapi_base: %v", got)
	}

	fake.FailNext(-1)
	if got := api("/sns/userinfo", url.Values{}); got["errcode"] != float64(-1) {
		t.Fatalf("a failure asked for: %v", got)
	}
}
