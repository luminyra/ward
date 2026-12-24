package wechat_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/ward/internal/adapter/wechat"
	"github.com/luminyra/ward/internal/adapter/wechat/wechattest"
	"github.com/luminyra/ward/internal/application/federation"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
)

const callback = "https://auth.example.test/oauth2/callback"

func provider(scope string) app.Provider {
	return app.Provider{
		ID: "wechat", Name: "WeChat", Kind: app.WeChat, Issuer: app.WeChatIssuer,
		WeChat: app.WeChatApps{
			Open: app.WeChatApp{AppID: "wxopen", Secret: "open-secret"}, MP: app.WeChatApp{AppID: "wxmp", Secret: "mp-secret"},
			MPScope: scope,
		},
	}
}

func start(t *testing.T, apps map[string]wechattest.App) (*wechattest.Fake, *wechat.Client) {
	t.Helper()
	fake := wechattest.New(apps)
	server := httptest.NewServer(fake.Handler())
	t.Cleanup(server.Close)
	return fake, wechat.New(wechat.Config{OpenURL: server.URL, APIURL: server.URL})
}

func platform() map[string]wechattest.App {
	return map[string]wechattest.App{
		"wxopen": {Secret: "open-secret", Platform: "acme"}, "wxmp": {Secret: "mp-secret", Platform: "acme"},
	}
}

// signIn goes through the fake as the person and returns who the client says
// signed in.
func signIn(t *testing.T, fake *wechattest.Fake, c *wechat.Client, p app.Provider, variant string, who wechattest.Person) (identity.External, error) {
	t.Helper()
	r := federation.Request{RedirectURI: callback, State: "state-1", Variant: variant}
	location, err := c.URL(t.Context(), p, r)
	if err != nil {
		t.Fatal(err)
	}
	answer, redirect, err := fake.Authorize(location, who)
	if err != nil {
		t.Fatalf("%s: %v", location, err)
	}
	if redirect != callback || answer.Get("state") != "state-1" {
		t.Fatalf("back to %s with %v", redirect, answer)
	}
	return c.Exchange(t.Context(), p, r, federation.Answer{Code: answer.Get("code")})
}

func TestURL(t *testing.T) {
	c := wechat.New(wechat.Config{})
	p := provider(app.SNSAPIBase)
	for variant, want := range map[string]string{
		app.WeChatOpen: "https://open.weixin.qq.com/connect/qrconnect?appid=wxopen&redirect_uri=" + url.QueryEscape(callback) +
			"&response_type=code&scope=snsapi_login&state=s%26t#wechat_redirect",
		app.WeChatMP: "https://open.weixin.qq.com/connect/oauth2/authorize?appid=wxmp&redirect_uri=" + url.QueryEscape(callback) +
			"&response_type=code&scope=snsapi_base&state=s%26t#wechat_redirect",
	} {
		got, err := c.URL(t.Context(), p, federation.Request{RedirectURI: callback, State: "s&t", Variant: variant})
		if err != nil || got != want {
			t.Errorf("%s: %s, %v", variant, got, err)
		}
	}
	if _, err := c.URL(t.Context(), p, federation.Request{Variant: "nope"}); !errors.Is(err, app.ErrUnknownProvider) {
		t.Errorf("an unknown variant: %v", err)
	}
}

func TestSignInWithBothApps(t *testing.T) {
	fake, c := start(t, platform())
	p := provider(app.SNSAPIUserInfo)
	ada := wechattest.Person{User: "ada", Nickname: " Ada ", Picture: "https://thirdwx.qlogo.cn/mmopen/ada/132"}
	byQR, err := signIn(t, fake, c, p, app.WeChatOpen, ada)
	if err != nil {
		t.Fatal(err)
	}
	inWeChat, err := signIn(t, fake, c, p, app.WeChatMP, ada)
	if err != nil {
		t.Fatal(err)
	}
	union := wechattest.UnionID("acme", "ada")
	if byQR.Subject != "unionid:"+union || inWeChat.Subject != byQR.Subject || byQR.Issuer != app.WeChatIssuer || byQR.Provider != "wechat" {
		t.Fatalf("by QR %+v, in WeChat %+v", byQR, inWeChat)
	}
	if byQR.Name != "Ada" || byQR.Picture != ada.Picture || inWeChat.Picture != ada.Picture || byQR.Email != "" || byQR.WeChat.OpenID != wechattest.OpenID("wxopen", "ada") ||
		inWeChat.WeChat.OpenID != wechattest.OpenID("wxmp", "ada") || inWeChat.WeChat.AppID != "wxmp" {
		t.Fatalf("by QR %+v %+v, in WeChat %+v", byQR, byQR.WeChat, inWeChat.WeChat)
	}
	// A code works once.
	r := federation.Request{RedirectURI: callback, State: "s", Variant: app.WeChatOpen}
	location, _ := c.URL(t.Context(), p, r)
	answer, _, _ := fake.Authorize(location, ada)
	if _, err := c.Exchange(t.Context(), p, r, federation.Answer{Code: answer.Get("code")}); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Exchange(t.Context(), p, r, federation.Answer{Code: answer.Get("code")}); !errors.Is(err, federation.ErrRefused) ||
		!strings.Contains(err.Error(), "40029") {
		t.Fatalf("a used code: %v", err)
	}
}

func TestSnsapiBase(t *testing.T) {
	fake, c := start(t, platform())
	p := provider(app.SNSAPIBase)
	// The token endpoint of snsapi_base gives no unionid here, and userinfo
	// is not asked.
	_, err := signIn(t, fake, c, p, app.WeChatMP, wechattest.Person{User: "ada"})
	if !errors.Is(err, federation.ErrRefused) || !strings.Contains(err.Error(), "unionid") {
		t.Fatalf("both apps without a unionid: %v", err)
	}
	if fake.Calls("/sns/userinfo") != 0 {
		t.Fatal("asked userinfo with snsapi_base")
	}
	// With the Official Account alone, the openid will do.
	p.WeChat.Open = app.WeChatApp{}
	who, err := signIn(t, fake, c, p, app.WeChatMP, wechattest.Person{User: "ada"})
	if err != nil {
		t.Fatal(err)
	}
	if who.Subject != "openid:wxmp:"+wechattest.OpenID("wxmp", "ada") || who.WeChat.UnionID != "" || who.Name != "" {
		t.Fatalf("got %+v", who)
	}
}

func TestNoPlatform(t *testing.T) {
	fake, c := start(t, map[string]wechattest.App{"wxopen": {Secret: "open-secret"}})
	p := provider("")
	p.WeChat.MP = app.WeChatApp{}
	who, err := signIn(t, fake, c, p, app.WeChatOpen, wechattest.Person{User: "ada", Nickname: "Ada"})
	if err != nil {
		t.Fatal(err)
	}
	if who.Subject != identity.WeChatSubject("wxopen", wechattest.OpenID("wxopen", "ada"), "") || who.Name != "Ada" {
		t.Fatalf("got %+v", who)
	}
}

func TestFailures(t *testing.T) {
	fake, c := start(t, platform())
	p := provider(app.SNSAPIUserInfo)
	ada := wechattest.Person{User: "ada"}
	for errcode, want := range map[int]error{-1: federation.ErrUnavailable, 45009: federation.ErrUnavailable, 40163: federation.ErrRefused} {
		fake.FailNext(errcode)
		if _, err := signIn(t, fake, c, p, app.WeChatOpen, ada); !errors.Is(err, want) {
			t.Errorf("errcode %d: %v", errcode, err)
		}
	}
	// userinfo failing.
	fake.FailNext(0) // the token endpoint answers errcode 0 as a failure of no kind: it has no token
	if _, err := signIn(t, fake, c, p, app.WeChatOpen, ada); !errors.Is(err, federation.ErrRefused) {
		t.Errorf("a token answer without a token: %v", err)
	}
	// A wrong secret.
	wrong := p
	wrong.WeChat.Open.Secret = "wrong"
	if _, err := signIn(t, fake, c, wrong, app.WeChatOpen, ada); !errors.Is(err, federation.ErrRefused) || strings.Contains(err.Error(), "wrong") {
		t.Errorf("a wrong secret: %v", err)
	}
	// A provider that lost the app of the sign-in.
	lost := p
	lost.WeChat.MP = app.WeChatApp{}
	if _, err := c.Exchange(t.Context(), lost, federation.Request{Variant: app.WeChatMP}, federation.Answer{Code: "c"}); !errors.Is(err, federation.ErrRefused) {
		t.Errorf("a lost app: %v", err)
	}
}

func TestUserInfoFailures(t *testing.T) {
	ada := wechattest.Person{User: "ada"}
	for name, tc := range map[string]struct {
		userinfo func(w http.ResponseWriter, r *http.Request)
		want     error
	}{
		"an errcode": {func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"errcode":40001,"errmsg":"invalid credential"}`))
		}, federation.ErrRefused},
		"another openid": {func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`{"openid":"someone-else"}`))
		}, federation.ErrRefused},
		"another unionid": {func(w http.ResponseWriter, r *http.Request) {
			_, _ = w.Write([]byte(`{"openid":"` + r.URL.Query().Get("openid") + `","unionid":"another"}`))
		}, federation.ErrRefused},
		"not JSON": {func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(`<html>`))
		}, federation.ErrUnavailable},
		"down": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusBadGateway)
		}, federation.ErrUnavailable},
		"refusing": {func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusForbidden)
		}, federation.ErrRefused},
		"slow": {func(_ http.ResponseWriter, r *http.Request) {
			select {
			case <-r.Context().Done():
			case <-time.After(2 * time.Second):
			}
		}, federation.ErrUnavailable},
	} {
		t.Run(name, func(t *testing.T) {
			fake := wechattest.New(platform())
			mux := http.NewServeMux()
			mux.Handle("/", fake.Handler())
			mux.HandleFunc("GET /sns/userinfo", tc.userinfo)
			server := httptest.NewServer(mux)
			t.Cleanup(server.Close)
			c := wechat.New(wechat.Config{OpenURL: server.URL, APIURL: server.URL, Timeout: 200 * time.Millisecond})
			if _, err := signIn(t, fake, c, provider(""), app.WeChatOpen, ada); !errors.Is(err, tc.want) {
				t.Fatalf("got %v", err)
			}
		})
	}
	// WeChat away altogether.
	server := httptest.NewServer(http.NotFoundHandler())
	server.Close()
	c := wechat.New(wechat.Config{APIURL: server.URL})
	_, err := c.Exchange(t.Context(), provider(""), federation.Request{Variant: app.WeChatOpen}, federation.Answer{Code: "c"})
	if !errors.Is(err, federation.ErrUnavailable) || strings.Contains(err.Error(), "open-secret") {
		t.Fatalf("got %v", err)
	}
}
