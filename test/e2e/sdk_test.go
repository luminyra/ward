//go:build integration

package e2e

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	accountv1 "github.com/luminyra/ward/api/gen/go/ward/account/v1"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/event"
	ward "github.com/luminyra/ward/sdk/go"
)

// received waits for a message of the channel.
func received[D any](t *testing.T, ch <-chan event.Message[D]) event.Message[D] {
	t.Helper()
	select {
	case m := <-ch:
		return m
	case <-time.After(30 * time.Second):
		t.Fatal("no webhook arrived")
		return event.Message[D]{}
	}
}

// An app's backend, built with the SDK alone, signs a user up and in, tells
// who calls it, and hears of the user and of the session's end.
func TestBackendWithTheSDK(t *testing.T) {
	t.Parallel()
	// ward's public URL, ahead of ward, so that it can be its issuer.
	var target atomic.Pointer[url.URL]
	public := httptest.NewServer(&httputil.ReverseProxy{Rewrite: func(r *httputil.ProxyRequest) { r.SetURL(target.Load()) }})
	t.Cleanup(public.Close)
	h := startAs(t, public.URL)
	base, err := url.Parse(h.c.base)
	if err != nil {
		t.Fatal(err)
	}
	target.Store(base)

	appID, _ := h.c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`).body["appId"].(string)
	key, _ := h.c.do("POST", "/v1/apps/"+appID+"/secretKeys", admin(), `{}`).body["secret"].(string)

	users, ended := make(chan event.Message[event.UserData], 10), make(chan event.Message[event.SessionData], 10)
	pushes := make(chan event.Message[event.PushTokensData], 10)
	var hooks atomic.Pointer[http.Handler]
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { (*hooks.Load()).ServeHTTP(w, r) }))
	t.Cleanup(backend.Close)
	secret := createWebhook(t, h.c, appID, backend.URL, "")
	handler, err := ward.Webhook{
		Events: ward.Events{
			User:         func(_ context.Context, m event.Message[event.UserData]) error { users <- m; return nil },
			SessionEnded: func(_ context.Context, m event.Message[event.SessionData]) error { ended <- m; return nil },
			PushTokensChanged: func(_ context.Context, m event.Message[event.PushTokensData]) error {
				pushes <- m
				return nil
			},
		},
		AppSecrets: map[string][]string{appID: {secret}},
	}.Handler()
	if err != nil {
		t.Fatal(err)
	}
	hooks.Store(&handler)

	client, err := ward.Dial(ward.ClientConfig{Address: h.svc.GRPCAddr().String(), SecretKeys: map[string]string{appID: key}, Insecure: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := client.Close(); err != nil {
			t.Error(err)
		}
	})
	if _, err := client.App("other"); !errors.Is(err, ward.ErrUnknownApp) {
		t.Fatalf("an app without a key: %v", err)
	}
	shop, err := client.App(appID)
	if err != nil {
		t.Fatal(err)
	}
	ctx := ward.ForEndUser(t.Context(), "203.0.113.9", "shop browser")
	if _, err := shop.Users.Register(ctx, &userv1.RegisterRequest{Email: "ada@example.test", Password: password}); err != nil {
		t.Fatal(err)
	}
	created := received(t, users)
	if created.ID == "" || created.Type != event.UserCreated || created.Data.AppID != appID || created.Data.User.Email != "ada@example.test" {
		t.Fatalf("created: %+v", created)
	}

	tokens, err := shop.Sessions.Login(ctx, &sessionv1.LoginRequest{Identifier: "ada@example.test", Password: password})
	if err != nil {
		t.Fatal(err)
	}
	verifier, err := ward.NewVerifier(ward.VerifierConfig{Issuer: public.URL, Apps: []string{"0193c3b0-0000-7000-8000-000000000001", appID}})
	if err != nil {
		t.Fatal(err)
	}
	var who ward.Identity
	api := verifier.HTTP(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) { who, _ = ward.FromContext(r.Context()) }))
	req := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/orders", nil)
	req.Header.Set("Authorization", "Bearer "+tokens.GetAccessToken())
	answer := httptest.NewRecorder()
	api.ServeHTTP(answer, req)
	if answer.Code != http.StatusOK || who.UserID != created.Data.User.UserID || who.SessionID == "" || who.Email != "ada@example.test" || who.EmailVerified {
		t.Fatalf("identified: %d %+v", answer.Code, who)
	}

	profile, err := shop.Accounts.GetProfile(ward.AsUser(t.Context(), tokens.GetAccessToken()), &accountv1.GetProfileRequest{})
	if err != nil || profile.GetUserId() != who.UserID {
		t.Fatalf("profile as the user: %v %v", profile, err)
	}
	if found, err := shop.Users.GetUser(t.Context(), &userv1.GetUserRequest{UserId: who.UserID}); err != nil || found.GetUserId() != who.UserID {
		t.Fatalf("look the user up: %v %v", found, err)
	}
	if set, err := shop.Users.UpdateUser(t.Context(), &userv1.UpdateUserRequest{UserId: who.UserID, Picture: new("ada/1.webp")}); err != nil || set.GetPicture() != "ada/1.webp" {
		t.Fatalf("set the user's picture: %v %v", set, err)
	}
	if m := received(t, users); m.Type != event.UserUpdated || m.Data.User.Picture != "ada/1.webp" {
		t.Fatalf("a new picture: %+v", m)
	}

	asAda := ward.AsUser(t.Context(), tokens.GetAccessToken())
	if _, err := shop.Accounts.SetPushToken(asAda, &accountv1.SetPushTokenRequest{Provider: "fcm", Token: "f1"}); err != nil {
		t.Fatal(err)
	}
	if m := received(t, pushes); m.Data.UserID != who.UserID || m.Data.SessionID != who.SessionID || !slices.Equal(m.Data.Providers, []string{"fcm"}) {
		t.Fatalf("registered: %+v", m)
	}
	targets, err := client.PushTargets(t.Context(), appID, who.UserID)
	if err != nil || len(targets) != 1 || targets[0].SessionID != who.SessionID || targets[0].Provider != "fcm" || targets[0].Token != "f1" {
		t.Fatalf("push targets: %+v %v", targets, err)
	}
	if err := client.UnregisterPushToken(t.Context(), appID, "fcm", "f1"); err != nil {
		t.Fatal(err)
	}
	if m := received(t, pushes); m.Data.SessionID != who.SessionID || len(m.Data.Providers) != 0 {
		t.Fatalf("unregistered: %+v", m)
	}

	if _, err := shop.Sessions.Logout(ctx, &sessionv1.LogoutRequest{RefreshToken: tokens.GetRefreshToken()}); err != nil {
		t.Fatal(err)
	}
	over := received(t, ended)
	if over.Data.SessionID != who.SessionID || over.Data.UserID != who.UserID || over.Data.Reason != event.ReasonLogout {
		t.Fatalf("ended: %+v", over)
	}
	h.secretsStayOutOfLogs(t, key, secret, tokens.GetRefreshToken())
}
