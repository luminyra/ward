package app_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"strconv"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

func pemKey(t *testing.T, curve elliptic.Curve) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(curve, rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

func TestProviders(t *testing.T) {
	a, err := app.New(uuid.NewV7(), "Shop", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	google := app.Provider{ID: "google", Name: " Google ", Issuer: "https://accounts.google.com", ClientID: "c", ClientSecret: "s"}
	apple := app.Provider{
		ID: "apple", Name: "Apple", Issuer: "https://appleid.apple.com", ClientID: "c", TeamID: "t", KeyID: "k",
		PrivateKey: pemKey(t, elliptic.P256()),
	}
	for _, p := range []app.Provider{google, apple} {
		if err := a.SetProvider(p); err != nil {
			t.Fatal(err)
		}
	}
	google.Name, google.ClientID = "Google", "another"
	if err := a.SetProvider(google); err != nil {
		t.Fatal(err)
	}
	if all := a.Providers(); len(all) != 2 || all[0] != google || all[1] != apple {
		t.Fatalf("got %+v", all)
	}

	change := func(base app.Provider, fn func(*app.Provider)) app.Provider {
		fn(&base)
		return base
	}
	for name, p := range map[string]app.Provider{
		"an ID with spaces":       change(google, func(p *app.Provider) { p.ID = "my google" }),
		"no name":                 change(google, func(p *app.Provider) { p.Name = " " }),
		"a public http issuer":    change(google, func(p *app.Provider) { p.Issuer = "http://accounts.google.com" }),
		"an issuer with a query":  change(google, func(p *app.Provider) { p.Issuer += "?a=b" }),
		"no client ID":            change(google, func(p *app.Provider) { p.ClientID = "" }),
		"no secret":               change(google, func(p *app.Provider) { p.ClientSecret = "" }),
		"a secret and a key":      change(apple, func(p *app.Provider) { p.ClientSecret = "s" }),
		"a key without its team":  change(apple, func(p *app.Provider) { p.TeamID = "" }),
		"a team without a key":    change(apple, func(p *app.Provider) { p.PrivateKey = "" }),
		"a key of another curve":  change(apple, func(p *app.Provider) { p.PrivateKey = pemKey(t, elliptic.P384()) }),
		"a key that is not PEM":   change(apple, func(p *app.Provider) { p.PrivateKey = "nope" }),
		"a PEM block with no key": change(apple, func(p *app.Provider) { p.PrivateKey = "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n" }),
	} {
		if err := a.SetProvider(p); err == nil {
			t.Errorf("%s was taken", name)
		}
	}

	for i := range app.MaxProviders - 2 {
		if err := a.SetProvider(change(google, func(p *app.Provider) { p.ID = "p" + strconv.Itoa(i) })); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.SetProvider(change(google, func(p *app.Provider) { p.ID = "one-more" })); err == nil {
		t.Error("one more than the most was taken")
	}
	if err := a.RemoveProvider("google"); err != nil {
		t.Fatal(err)
	}
	if _, ok := a.Provider("google"); ok {
		t.Error("removed, yet there")
	}
	if err := a.RemoveProvider("google"); !errors.Is(err, app.ErrUnknownProvider) {
		t.Errorf("got %v", err)
	}
}

func TestWeChatProviders(t *testing.T) {
	a, err := app.New(uuid.NewV7(), "Shop", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	open := app.WeChatApp{AppID: "wx0123456789abcdef", Secret: "open-secret"}
	mp := app.WeChatApp{AppID: "wxfedcba9876543210", Secret: "mp-secret"}
	both := app.Provider{ID: "wechat", Name: "WeChat", Kind: app.WeChat, WeChat: app.WeChatApps{Open: open, MP: mp, SignUp: true}}
	if err := a.SetProvider(both); err != nil {
		t.Fatal(err)
	}
	got, _ := a.Provider("wechat")
	if got.Issuer != app.WeChatIssuer || got.WeChat.MPScope != app.SNSAPIUserInfo || !got.IsWeChat() || !got.SignsUpWithoutAddress() {
		t.Fatalf("got %+v", got)
	}
	for inWeChat, want := range map[bool]string{true: app.WeChatMP, false: app.WeChatOpen} {
		if v := got.WeChatVariant(inWeChat); v != want {
			t.Errorf("in WeChat %v: %q", inWeChat, v)
		}
	}
	if w, ok := got.WeChatApp(app.WeChatMP); !ok || w != mp {
		t.Errorf("mp: %+v %v", w, ok)
	}
	if _, ok := got.WeChatApp("nope"); ok {
		t.Error("an unknown variant")
	}

	onlyMP := both
	onlyMP.WeChat.Open = app.WeChatApp{}
	if v := onlyMP.WeChatVariant(false); v != "" {
		t.Errorf("an Official Account outside WeChat: %q", v)
	}
	if _, ok := onlyMP.WeChatApp(app.WeChatOpen); ok {
		t.Error("a website app that is not there")
	}
	onlyOpen := both
	onlyOpen.WeChat.MP = app.WeChatApp{}
	if v := onlyOpen.WeChatVariant(true); v != "" {
		t.Errorf("a website app inside WeChat: %q", v)
	}
	google := app.Provider{ID: "google", Name: "Google", Issuer: "https://accounts.google.com", ClientID: "c", ClientSecret: "s"}
	if google.WeChatVariant(true) != "" || google.SignsUpWithoutAddress() {
		t.Error("an OpenID Provider as WeChat")
	}

	change := func(fn func(*app.Provider)) app.Provider {
		p := both
		fn(&p)
		return p
	}
	for name, p := range map[string]app.Provider{
		"an unknown kind":     change(func(p *app.Provider) { p.Kind = "saml" }),
		"no app":              change(func(p *app.Provider) { p.WeChat.Open, p.WeChat.MP = app.WeChatApp{}, app.WeChatApp{} }),
		"a secret alone":      change(func(p *app.Provider) { p.WeChat.Open = app.WeChatApp{Secret: "s"} }),
		"no secret":           change(func(p *app.Provider) { p.WeChat.MP.Secret = "" }),
		"a bad AppID":         change(func(p *app.Provider) { p.WeChat.Open.AppID = "wx 01" }),
		"another issuer":      change(func(p *app.Provider) { p.Issuer = "https://example.test" }),
		"a client ID":         change(func(p *app.Provider) { p.ClientID = "c" }),
		"an unknown scope":    change(func(p *app.Provider) { p.WeChat.MPScope = "snsapi_login" }),
		"no name":             change(func(p *app.Provider) { p.Name = "" }),
		"an ID with capitals": change(func(p *app.Provider) { p.ID = "WeChat" }),
	} {
		if err := a.SetProvider(p); err == nil {
			t.Errorf("%s was taken", name)
		}
	}
	if err := a.SetProvider(change(func(p *app.Provider) { p.WeChat.MPScope = app.SNSAPIBase })); err != nil {
		t.Fatal(err)
	}
}
