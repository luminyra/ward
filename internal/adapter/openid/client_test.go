package openid_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/adapter/openid"
	"github.com/luminyra/ward/internal/application/federation"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/clock"
)

// provider is an OpenID Provider whose answers a test bends.
type provider struct {
	*httptest.Server
	signer *seal.Signer
	// discovery changes the discovery document, and claims the ID token's.
	discovery func(map[string]any)
	claims    map[string]any
	audience  []string
	// status, if set, is how the token endpoint answers instead.
	status int
}

func newProvider(t *testing.T) *provider {
	t.Helper()
	key, err := seal.GenerateKey("ES256")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	p := &provider{Server: httptest.NewServer(mux), claims: map[string]any{"nonce": "n"}, audience: []string{"client"}}
	t.Cleanup(p.Close)
	if p.signer, err = seal.NewSigner(seal.SignerConfig{Issuer: p.URL, Keys: ring}); err != nil {
		t.Fatal(err)
	}
	mux.HandleFunc("GET /.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		document := map[string]any{
			"issuer": p.URL, "authorization_endpoint": p.URL + "/auth", "token_endpoint": p.URL + "/token", "jwks_uri": p.URL + "/jwks",
		}
		if p.discovery != nil {
			p.discovery(document)
		}
		_ = json.NewEncoder(w).Encode(document)
	})
	mux.Handle("GET /jwks", ring.Handler(0))
	mux.HandleFunc("POST /token", func(w http.ResponseWriter, r *http.Request) {
		if p.status != 0 {
			w.WriteHeader(p.status)
			_, _ = w.Write([]byte(`{"error":"invalid_client"}`))
			return
		}
		signed, err := p.signer.Sign(r.Context(), seal.Token{Subject: "sub", Audience: p.audience, Extra: p.claims})
		if err != nil {
			t.Error(err)
		}
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": signed})
	})
	return p
}

func (p *provider) app() app.Provider {
	return app.Provider{ID: "test", Name: "Test", Issuer: p.URL, ClientID: "client", ClientSecret: "secret"}
}

var request = federation.Request{RedirectURI: "https://auth.example.test/oauth2/callback", State: "s", Nonce: "n", Verifier: "v"}

func TestSignInAtAProvider(t *testing.T) {
	p := newProvider(t)
	c := openid.New(clock.Fixed(time.Now()))
	location, err := c.URL(t.Context(), p.app(), request)
	if err != nil {
		t.Fatal(err)
	}
	to, err := url.Parse(location)
	if err != nil || to.Query().Get("scope") != "openid email profile" || to.Query().Has("response_mode") ||
		to.Query().Get("prompt") != "select_account" {
		t.Fatalf("got %s, %v", location, err)
	}
	p.claims = map[string]any{"nonce": "n", "email": "ada@example.test", "email_verified": true, "name": "Ada", "azp": "client", "picture": "https://photos.example.test/ada"}
	got, err := c.Exchange(t.Context(), p.app(), request, federation.Answer{Code: "c", User: "not JSON"})
	if err != nil || got.Subject != "sub" || got.Issuer != p.URL || got.Provider != "test" || !got.EmailVerified || got.Name != "Ada" ||
		got.Picture != "https://photos.example.test/ada" {
		t.Fatalf("got %+v, %v", got, err)
	}
	// Claims of another type are as none.
	p.claims = map[string]any{"nonce": "n", "email": 1, "email_verified": "yes", "picture": []string{"x"}}
	got, err = c.Exchange(t.Context(), p.app(), request, federation.Answer{Code: "c"})
	if err != nil || got.Email != "" || got.EmailVerified || got.Name != "" || got.Picture != "" {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestExchangeRefuses(t *testing.T) {
	for name, bend := range map[string]func(*provider){
		"another request's nonce": func(p *provider) { p.claims["nonce"] = "other" },
		"no nonce":                func(p *provider) { delete(p.claims, "nonce") },
		"another audience":        func(p *provider) { p.audience = []string{"other"} },
		"another party":           func(p *provider) { p.audience, p.claims["azp"] = []string{"client", "other"}, "other" },
		"a refused code":          func(p *provider) { p.status = http.StatusBadRequest },
	} {
		p := newProvider(t)
		bend(p)
		_, err := openid.New(clock.Fixed(time.Now())).Exchange(t.Context(), p.app(), request, federation.Answer{Code: "c"})
		if !errors.Is(err, federation.ErrRefused) {
			t.Errorf("%s: %v", name, err)
		}
	}
	p := newProvider(t)
	p.status = http.StatusBadGateway
	c := openid.New(clock.Fixed(time.Now()))
	if _, err := c.Exchange(t.Context(), p.app(), request, federation.Answer{}); !errors.Is(err, federation.ErrUnavailable) {
		t.Errorf("a failing token endpoint: %v", err)
	}
}

func TestDiscoveryIsChecked(t *testing.T) {
	for name, bend := range map[string]func(map[string]any){
		"another issuer":          func(d map[string]any) { d["issuer"] = "https://evil.test" },
		"an endpoint in the open": func(d map[string]any) { d["token_endpoint"] = "http://evil.example.com/token" },
		"no authorization":        func(d map[string]any) { delete(d, "authorization_endpoint") },
	} {
		p := newProvider(t)
		p.discovery = bend
		if _, err := openid.New(clock.Fixed(time.Now())).URL(t.Context(), p.app(), request); !errors.Is(err, federation.ErrUnavailable) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

func TestPrompt(t *testing.T) {
	for _, tc := range []struct {
		supported []string
		fresh     bool
		want      string
	}{
		{nil, true, "select_account"},
		{[]string{"login", "select_account"}, true, "login"},
		{[]string{"login", "select_account"}, false, "select_account"},
		{[]string{"none", "consent"}, false, ""},
	} {
		p := newProvider(t)
		p.discovery = func(d map[string]any) { d["prompt_values_supported"] = tc.supported }
		asked := request
		asked.Fresh = tc.fresh
		location, err := openid.New(clock.Fixed(time.Now())).URL(t.Context(), p.app(), asked)
		if err != nil {
			t.Fatal(err)
		}
		if to, err := url.Parse(location); err != nil || to.Query().Get("prompt") != tc.want {
			t.Errorf("%v, fresh %v: %s", tc.supported, tc.fresh, location)
		}
	}
}

// moving is a clock the test turns.
type moving struct{ now time.Time }

func (m *moving) Now() time.Time { return m.now }

func TestDiscoveryIsKeptWhileTheProviderIsAway(t *testing.T) {
	p := newProvider(t)
	at := &moving{time.Now()}
	c := openid.New(at)
	if _, err := c.URL(t.Context(), p.app(), request); err != nil {
		t.Fatal(err)
	}
	config := p.app()
	p.Close()
	at.now = at.now.Add(2 * time.Hour)
	for range 2 {
		location, err := c.URL(t.Context(), config, request)
		if err != nil || !strings.HasPrefix(location, config.Issuer+"/auth?") {
			t.Fatalf("got %q, %v", location, err)
		}
	}
	if _, err := c.Exchange(t.Context(), config, request, federation.Answer{}); !errors.Is(err, federation.ErrUnavailable) {
		t.Errorf("exchange with a provider that is away: %v", err)
	}
}

func TestConcurrentDiscovery(t *testing.T) {
	p := newProvider(t)
	var calls atomic.Int32
	p.discovery = func(map[string]any) { calls.Add(1); time.Sleep(20 * time.Millisecond) }
	c := openid.New(clock.Fixed(time.Now()))
	var group sync.WaitGroup
	for range 16 {
		group.Go(func() {
			if _, err := c.URL(t.Context(), p.app(), request); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	if n := calls.Load(); n != 1 {
		t.Fatalf("discovery fetched %d times", n)
	}
}
