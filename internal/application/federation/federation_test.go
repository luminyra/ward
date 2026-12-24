package federation_test

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/federation"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/identity/identitytest"
	"github.com/luminyra/ward/pkg/clock"
)

// upstream records what it was asked.
type upstream struct {
	name    string
	request federation.Request
	err     error
}

func (u *upstream) URL(_ context.Context, p app.Provider, r federation.Request) (string, error) {
	u.request = r
	return u.name + ":" + p.ID, nil
}

func (u *upstream) Exchange(_ context.Context, p app.Provider, r federation.Request, a federation.Answer) (identity.External, error) {
	u.request = r
	return identity.External{Provider: p.ID, Subject: u.name + ":" + a.Code, Picture: "https://photos.example.test/" + p.ID}, u.err
}

type apps struct{ a *app.App }

func (s apps) Get(_ context.Context, id uuid.UUID) (*app.App, error) {
	if id != s.a.ID() {
		return nil, app.ErrNotFound
	}
	return s.a, nil
}

func TestWeChatGoesToWeChat(t *testing.T) {
	a, err := app.New(uuid.NewV7(), "Shop", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range []app.Provider{
		{ID: "google", Name: "Google", Issuer: "https://accounts.google.com", ClientID: "c", ClientSecret: "s", TakePicture: true},
		{ID: "wechat", Name: "WeChat", Kind: app.WeChat, WeChat: app.WeChatApps{Open: app.WeChatApp{AppID: "wxopen", Secret: "s"}}},
	} {
		if err := a.SetProvider(p); err != nil {
			t.Fatal(err)
		}
	}
	memory := identitytest.NewMemory()
	oidc, wechat := &upstream{name: "oidc"}, &upstream{name: "wechat"}
	s := &federation.Service{Apps: apps{a}, Flows: memory.Flows(), Upstream: oidc, WeChat: wechat, RedirectURI: "https://auth.test/cb", Clock: clock.Fixed(time.Now())}

	location, token, err := s.Begin(t.Context(), federation.Start{App: a, Provider: "wechat", Query: "q=1"})
	if err != nil || location != "wechat:wechat" || wechat.request.Variant != app.WeChatOpen || wechat.request.State != token {
		t.Fatalf("got %s, %+v, %v", location, wechat.request, err)
	}
	f, err := s.Return(t.Context(), token)
	if err != nil || f.Variant != app.WeChatOpen {
		t.Fatalf("returned %+v, %v", f, err)
	}
	who, err := s.Identify(t.Context(), f, token, federation.Answer{Code: "c"})
	if err != nil || who.Subject != "wechat:c" || who.Picture != "" || wechat.request.Variant != app.WeChatOpen {
		t.Fatalf("identified %+v, %v", who, err)
	}

	// Inside WeChat, a provider without an Official Account is not offered.
	if _, _, err := s.Begin(t.Context(), federation.Start{App: a, Provider: "wechat", InWeChat: true}); !errors.Is(err, app.ErrUnknownProvider) {
		t.Fatalf("in WeChat: %v", err)
	}
	// Others go to their OpenID Provider.
	if location, _, err := s.Begin(t.Context(), federation.Start{App: a, Provider: "google", InWeChat: true}); err != nil || location != "oidc:google" ||
		oidc.request.Variant != "" {
		t.Fatalf("google: %s, %v", location, err)
	}
	// Only a provider that is set to gives its picture.
	who, err = s.Identify(t.Context(), &identity.Flow{AppID: a.ID(), Provider: "google"}, "", federation.Answer{Code: "c"})
	if err != nil || who.Picture != "https://photos.example.test/google" {
		t.Fatalf("identified %+v, %v", who, err)
	}
	oidc.err = federation.ErrRefused
	if _, err := s.Identify(t.Context(), &identity.Flow{AppID: a.ID(), Provider: "google"}, "", federation.Answer{}); !errors.Is(err, federation.ErrRefused) {
		t.Fatalf("refused: %v", err)
	}
}
