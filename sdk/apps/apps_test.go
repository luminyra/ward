package apps_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/seal"
	ward "github.com/luminyra/ward/sdk"
	"github.com/luminyra/ward/sdk/apps"
)

// fake is a ward with the app shop, whose key is sk_shop.
type fake struct {
	*httptest.Server
	asked atomic.Int64
	down  atomic.Bool
}

func newFake(t *testing.T) *fake {
	t.Helper()
	f := &fake{}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.down.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		switch r.URL.Path {
		case "/oauth2/apps":
			f.asked.Add(1)
			all := []ward.AppProfile{}
			if slices.Contains(r.URL.Query()["app_id"], "shop") {
				all = append(all, ward.AppProfile{AppID: "shop", Name: "Shop", IconURL: "https://auth.test/128.png"})
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"apps": all})
		case "/oauth2/revoke":
			if r.FormValue("client_id") != "shop" || r.FormValue("client_secret") != "sk_shop" {
				w.WriteHeader(http.StatusUnauthorized)
				_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
			}
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func TestProfiles(t *testing.T) {
	f, now := newFake(t), time.Unix(1_800_000_000, 0)
	d := &apps.Directory{URL: f.URL, Now: func() time.Time { return now }}
	shop := ward.AppProfile{AppID: "shop", Name: "Shop", IconURL: "https://auth.test/128.png"}
	check := func(what string, asked int64) {
		t.Helper()
		got := d.Profiles(t.Context(), "shop", "none")
		if got["shop"] != shop || got["none"] != (ward.AppProfile{AppID: "none", Name: "none"}) || f.asked.Load() != asked {
			t.Errorf("%s: %v after %d questions", what, got, f.asked.Load())
		}
	}
	check("at first", 1)
	check("known", 1)
	now = now.Add(2 * time.Minute)
	check("old", 2)

	// While ward does not answer, what is known stays, and ward is left alone.
	now = now.Add(2 * time.Minute)
	f.down.Store(true)
	check("down", 2)
	f.down.Store(false)
	check("just after", 2)
	now = now.Add(time.Minute)
	check("up", 3)

	// Who gives up says nothing of ward.
	now = now.Add(2 * time.Minute)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if got := d.Profiles(gone, "shop"); got["shop"] != shop {
		t.Errorf("canceled: %v", got)
	}
	check("the next", 4)
}

func TestHasAndCheckKey(t *testing.T) {
	f := newFake(t)
	d := &apps.Directory{URL: f.URL, Client: f.Client(), Timeout: time.Second}
	for app, want := range map[string]bool{"shop": true, "none": false} {
		if got, err := d.Has(t.Context(), app); err != nil || got != want {
			t.Errorf("has %s: %v, %v", app, got, err)
		}
	}
	for _, c := range []struct {
		app, key string
		want     bool
	}{{"shop", "sk_shop", true}, {"shop", "sk_blog", false}, {"blog", "sk_shop", false}} {
		if got, err := d.CheckKey(t.Context(), c.app, c.key); err != nil || got != c.want {
			t.Errorf("%s of %s: %v, %v", c.key, c.app, got, err)
		}
	}
	f.down.Store(true)
	if _, err := d.Has(t.Context(), "shop"); err == nil {
		t.Error("has an app while ward is down")
	}
	if ok, err := d.CheckKey(t.Context(), "shop", "sk_shop"); err == nil || ok {
		t.Error("checked a key while ward is down")
	}
}

func TestVerifier(t *testing.T) {
	key, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: "https://ward.test", Keys: ring, Type: seal.AccessTokenType})
	if err != nil {
		t.Fatal(err)
	}
	keys := httptest.NewServer(ring.Handler(time.Minute))
	defer keys.Close()
	token := func(app string) string {
		s, err := signer.Sign(t.Context(), seal.Token{Subject: "u1", Audience: []string{app}, TTL: time.Minute})
		if err != nil {
			t.Fatal(err)
		}
		return "Bearer " + s
	}

	var served []string
	v := &apps.Verifier{Apps: func() []string { return served }, Config: ward.VerifierConfig{Issuer: "https://ward.test", JWKSURL: keys.URL}}
	if _, err := v.Authenticate(t.Context(), token("shop")); !errors.Is(err, apps.ErrNoApps) {
		t.Errorf("without an app: %v", err)
	}
	served = []string{"shop"}
	ctx, err := v.Authenticate(t.Context(), token("shop"))
	if id, _ := ward.FromContext(ctx); err != nil || id.AppID != "shop" || id.UserID != "u1" {
		t.Errorf("shop: %+v, %v", id, err)
	}
	if _, err := v.Authenticate(t.Context(), token("blog")); err == nil {
		t.Error("took a token of an app that is not served")
	}
	first, _ := v.Current()
	if again, _ := v.Current(); again != first {
		t.Error("a new verifier for the same apps")
	}
	served = []string{"blog", "shop"}
	if _, err := v.Authenticate(t.Context(), token("blog")); err != nil {
		t.Errorf("an app that was added: %v", err)
	}

	v = &apps.Verifier{Apps: func() []string { return served }}
	if _, err := v.Current(); err == nil {
		t.Error("a verifier without an issuer")
	}
}
