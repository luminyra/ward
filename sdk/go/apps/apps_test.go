package apps_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/luminyra/seal"
	"github.com/luminyra/seal/pass"
	"github.com/luminyra/ward/event"
	ward "github.com/luminyra/ward/sdk/go"
	"github.com/luminyra/ward/sdk/go/apps"
	"google.golang.org/grpc"
	"google.golang.org/grpc/metadata"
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
		case "/v1/access/key":
			switch r.Header.Get("Authorization") {
			case "Bearer rk_shop":
				_, _ = w.Write([]byte(`{"appId":"shop","readOnly":true}`))
			case "Bearer rk_full":
				_, _ = w.Write([]byte(`{"appId":"shop"}`))
			default:
				w.WriteHeader(http.StatusUnauthorized)
			}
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
	for _, c := range []struct {
		app, key string
		want     bool
	}{{"shop", "rk_shop", true}, {"shop", "rk_blog", false}, {"blog", "rk_shop", false}, {"shop", "rk_full", false}, {"shop", "sk_shop", false}} {
		if got, err := d.CheckReader(t.Context(), c.app, c.key); err != nil || got != c.want {
			t.Errorf("%s of %s only reads: %v, %v", c.key, c.app, got, err)
		}
	}
	for _, c := range []struct {
		app, key     string
		ok, readOnly bool
	}{
		{"shop", "sk_shop", true, false},
		{"shop", "rk_shop", true, true},
		{"shop", "rk_full", true, false},
		{"shop", "rk_blog", false, false},
		{"blog", "rk_shop", false, false},
	} {
		if ok, readOnly, err := d.KeyAccess(t.Context(), c.app, c.key); err != nil || ok != c.ok || readOnly != c.readOnly {
			t.Errorf("%s of %s: %v, %v, %v", c.key, c.app, ok, readOnly, err)
		}
	}
	f.down.Store(true)
	if ok, err := d.CheckReader(t.Context(), "shop", "rk_shop"); err == nil || ok {
		t.Error("checked a key that only reads while ward is down")
	}
	if _, err := d.Has(t.Context(), "shop"); err == nil {
		t.Error("has an app while ward is down")
	}
	if ok, err := d.CheckKey(t.Context(), "shop", "sk_shop"); err == nil || ok {
		t.Error("checked a key while ward is down")
	}
}

// Who asks while somebody else does waits for the names that nobody knows yet,
// and for no others.
// An app is removed on ward's own word alone, whoever sent the event.
func TestWhenDeleted(t *testing.T) {
	f, now := newFake(t), time.Unix(1_800_000_000, 0)
	var logs strings.Builder
	logger := slog.New(slog.NewTextHandler(&logs, nil))
	d := &apps.Directory{URL: f.URL, Now: func() time.Time { return now }}
	var removed []string
	boom := errors.New("boom")
	var fails error
	remove := func(_ context.Context, app string) error {
		removed = append(removed, app)
		return fails
	}
	tell := func(d *apps.Directory, app string, ago time.Duration) error {
		removed = nil
		return d.WhenDeleted(remove, logger)(t.Context(), event.Message[event.AppData]{ID: "evt", Type: event.AppDeleted, Timestamp: now.Add(-ago), Data: event.AppData{AppID: app}})
	}
	if err := tell(d, "gone", 0); err != nil || !slices.Equal(removed, []string{"gone"}) {
		t.Errorf("an app that ward does not have: %v, removed %v", err, removed)
	}
	fails = boom
	if err := tell(d, "gone", 0); !errors.Is(err, boom) {
		t.Errorf("a failed removal: %v", err)
	}
	fails = nil
	if err := tell(d, "shop", 9*time.Minute); err == nil || len(removed) > 0 || logs.Len() > 0 {
		t.Errorf("an app that ward still has: %v, removed %v", err, removed)
	}
	if err := tell(d, "shop", 10*time.Minute); err != nil || len(removed) > 0 || !strings.Contains(logs.String(), "app=shop event=evt") {
		t.Errorf("the same ten minutes on: %v, removed %v, logged %s", err, removed, logs.String())
	}
	if err := tell(d, "", 0); err != nil || len(removed) > 0 {
		t.Errorf("no app: %v, removed %v", err, removed)
	}
	f.down.Store(true)
	if err := tell(d, "gone", time.Hour); err == nil || len(removed) > 0 {
		t.Errorf("ward is down: %v, removed %v", err, removed)
	}
	for _, none := range []*apps.Directory{nil, {}} {
		logs.Reset()
		if err := tell(none, "gone", 0); err != nil || len(removed) > 0 || !strings.Contains(logs.String(), "level=ERROR") {
			t.Errorf("nobody to ask: %v, removed %v, logged %s", err, removed, logs.String())
		}
	}
}

func TestProfilesAtOnce(t *testing.T) {
	asked, answer := make(chan struct{}, 10), make(chan struct{})
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked <- struct{}{}
		<-answer
		all := []ward.AppProfile{}
		for _, id := range r.URL.Query()["app_id"] {
			all = append(all, ward.AppProfile{AppID: id, Name: "The " + id})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"apps": all})
	}))
	defer s.Close()
	var clock atomic.Int64
	d := &apps.Directory{URL: s.URL, Now: func() time.Time { return time.Unix(clock.Load(), 0) }}
	got := make(chan string, 10)
	ask := func(ctx context.Context, id string) { go func() { got <- d.Profiles(ctx, id)[id].Name }() }

	ask(t.Context(), "shop")
	<-asked
	ask(t.Context(), "shop")
	ask(t.Context(), "blog")
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	ask(gone, "shop") // who gives up gets the ID.
	if name := <-got; name != "shop" {
		t.Errorf("who gave up: %q", name)
	}
	close(answer)
	names := []string{<-got, <-got, <-got}
	slices.Sort(names)
	if !slices.Equal(names, []string{"The blog", "The shop", "The shop"}) || len(asked) != 1 {
		t.Errorf("%q after %d more questions", names, len(asked))
	}

	// What is known, if old, is there at once.
	<-asked
	answer = make(chan struct{})
	clock.Store(1000)
	ask(t.Context(), "shop")
	<-asked
	if name := d.Profiles(t.Context(), "shop")["shop"].Name; name != "The shop" {
		t.Errorf("old: %q", name)
	}
	close(answer)
	<-got
}

// issuer is a ward that signs tokens and serves its keys.
type issuer struct {
	*httptest.Server
	signer *seal.Signer
	asked  atomic.Int64
	down   atomic.Bool
}

func newIssuer(t *testing.T) *issuer {
	t.Helper()
	key, err := seal.GenerateKey("EdDSA")
	if err != nil {
		t.Fatal(err)
	}
	ring, err := seal.NewKeyRing(key)
	if err != nil {
		t.Fatal(err)
	}
	x := &issuer{}
	if x.signer, err = seal.NewSigner(seal.SignerConfig{Issuer: "https://ward.test", Keys: ring, Type: seal.AccessTokenType}); err != nil {
		t.Fatal(err)
	}
	keys := ring.Handler(time.Minute)
	x.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		x.asked.Add(1)
		if x.down.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		keys.ServeHTTP(w, r)
	}))
	t.Cleanup(x.Close)
	return x
}

func (x *issuer) token(t *testing.T, app string) string {
	t.Helper()
	s, err := x.signer.Sign(t.Context(), seal.Token{Subject: "u1", Audience: []string{app}, TTL: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	return "Bearer " + s
}

func TestVerifier(t *testing.T) {
	x := newIssuer(t)
	var served []string
	v := &apps.Verifier{Apps: func() []string { return served }, Config: ward.VerifierConfig{Issuer: "https://ward.test", JWKSURL: x.URL}}
	take := func(app string, want error) {
		t.Helper()
		ctx, err := v.Authenticate(t.Context(), x.token(t, app))
		id, ok := ward.FromContext(ctx)
		if !errors.Is(err, want) || (err == nil) != ok || ok && (id.AppID != app || id.UserID != "u1") {
			t.Errorf("%s with %q served: %+v, %v, want %v", app, served, id, err, want)
		}
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		r.Header.Set("Authorization", x.token(t, app))
		ctx, err = v.AuthenticateRequest(r)
		if other, ok := ward.FromContext(ctx); !errors.Is(err, want) || (err == nil) != ok || other.AppID != id.AppID || other.UserID != id.UserID {
			t.Errorf("a request of %s with %q served: %+v, %v, want %v", app, served, other, err, want)
		}
	}
	take("shop", apps.ErrNoApps)
	take("shop", apps.ErrNotServed)
	for _, err := range []error{apps.ErrNotServed, apps.ErrNoApps} {
		if f, ok := errors.AsType[interface {
			error
			Forbidden() bool
		}](err); !ok || !f.Forbidden() {
			t.Errorf("%v would not be a 403", err)
		}
	}
	served = []string{"shop"}
	take("shop", nil)
	take("blog", seal.ErrUnauthenticated)

	// Ward goes away. Whatever is turned on and off, its keys stay.
	x.down.Store(true)
	for _, served = range [][]string{{"blog", "shop"}, {"shop"}, {"news", "shop"}, {"blog"}, {"shop", "blog", "news"}} {
		for _, app := range []string{"shop", "blog", "news"} {
			switch {
			case slices.Contains(served, app):
				take(app, nil)
			case app != "news": // news was not served before.
				take(app, apps.ErrNotServed)
			}
		}
	}
	served = nil
	take("shop", apps.ErrNoApps)
	take("other", seal.ErrUnauthenticated) // a token is checked even so.
	if _, err := v.Authenticate(t.Context(), "Bearer nonsense"); !errors.Is(err, seal.ErrUnauthenticated) {
		t.Errorf("no token: %v", err)
	}
	if n := x.asked.Load(); n != 1 {
		t.Errorf("asked ward for its keys %d times", n)
	}

	served = []string{"shop"}
	v = &apps.Verifier{Apps: func() []string { return served }}
	if _, err := v.Authenticate(t.Context(), x.token(t, "shop")); err == nil {
		t.Error("a verifier without an issuer")
	}
}

// What is refused though the token is right is in the log, with the app.
func TestVerifierLogs(t *testing.T) {
	x := newIssuer(t)
	served := []string{"shop"}
	var log strings.Builder
	v := &apps.Verifier{Apps: func() []string { return served }, Config: ward.VerifierConfig{Issuer: "https://ward.test", JWKSURL: x.URL},
		Logger: slog.New(slog.NewTextHandler(&log, nil))}
	lines := func(app string) string {
		token := x.token(t, app)
		log.Reset()
		_, _ = v.Authenticate(grpc.NewContextWithServerTransportStream(t.Context(), method("/shop.v1.Shop/Buy")), token)
		return log.String()
	}
	if got := lines("shop") + lines("blog"); got != "" {
		t.Errorf("logged %s", got)
	}
	for _, served = range [][]string{{"blog"}, nil} {
		if got := lines("shop"); strings.Count(got, "\n") != 1 || !strings.Contains(got, "level=INFO") || !strings.Contains(got, "app=shop rpc.method=/shop.v1.Shop/Buy") || strings.Contains(got, "u1") {
			t.Errorf("with %q served, logged %q", served, got)
		}
	}
}

// method is the transport of a call of an RPC.
type method string

func (m method) Method() string             { return string(m) }
func (method) SetHeader(metadata.MD) error  { return nil }
func (method) SendHeader(metadata.MD) error { return nil }
func (method) SetTrailer(metadata.MD) error { return nil }

// The identities that a gateway signed are held to the same.
func TestVerifierBehindGateway(t *testing.T) {
	secret := []byte("0123456789abcdef0123456789abcdef")
	gateway, err := pass.NewSigner(pass.SignerConfig{Secret: secret})
	if err != nil {
		t.Fatal(err)
	}
	served := []string{"shop"}
	v := &apps.Verifier{Apps: func() []string { return served }, Config: ward.VerifierConfig{
		Issuer: "https://ward.test", GatewaySecrets: []string{base64.StdEncoding.EncodeToString(secret)},
	}}
	read := func(app string) error {
		headers := pass.MapCarrier{}
		if err := gateway.Write(headers, pass.Identity{Issuer: "https://ward.test", Subject: "u1", App: app}); err != nil {
			t.Fatal(err)
		}
		id, err := v.ReadIdentity(headers)
		if err == nil && (id.AppID != app || id.UserID != "u1") {
			t.Errorf("read %+v", id)
		}
		md := metadata.MD{}
		for name, value := range headers {
			md.Set(name, value)
		}
		if _, other := v.Authenticate(metadata.NewIncomingContext(t.Context(), md), ""); (other == nil) != (err == nil) || err != nil && errors.Is(other, apps.ErrNotServed) != errors.Is(err, apps.ErrNotServed) {
			t.Errorf("%s: %v read, and %v authenticated", app, err, other)
		}
		r := httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/", nil)
		for name, value := range headers {
			r.Header.Set(name, value)
		}
		if _, other := v.AuthenticateRequest(r); (other == nil) != (err == nil) || errors.Is(other, apps.ErrNotServed) != errors.Is(err, apps.ErrNotServed) {
			t.Errorf("%s: %v read, and %v for the request", app, err, other)
		}
		return err
	}
	if err := read("shop"); err != nil {
		t.Error(err)
	}
	if err := read("blog"); !errors.Is(err, seal.ErrUnauthenticated) {
		t.Errorf("another app: %v", err)
	}
	served = []string{"blog"}
	if err := read("shop"); !errors.Is(err, apps.ErrNotServed) {
		t.Errorf("an app that was turned off: %v", err)
	}
	served = nil
	if err := read("shop"); !errors.Is(err, apps.ErrNoApps) {
		t.Errorf("no app: %v", err)
	}
}

// A token stays good after its session ended; the service that heard of it
// refuses it all the same.
func TestVerifierOfEnded(t *testing.T) {
	x := newIssuer(t)
	ended := &ward.Ended{}
	v := &apps.Verifier{Apps: func() []string { return []string{"shop"} }, Config: ward.VerifierConfig{Issuer: "https://ward.test", JWKSURL: x.URL}, Ended: ended}
	token := x.token(t, "shop")
	if _, err := v.Authenticate(t.Context(), token); err != nil {
		t.Fatal(err)
	}
	body := `{"type":"user.updated","timestamp":"` + time.Now().Format(time.RFC3339Nano) + `","data":{"appId":"shop","user":{"userId":"u1","disabled":true}}}`
	if err := ended.Events().Handle(t.Context(), "evt", []byte(body)); err != nil {
		t.Fatal(err)
	}
	if ctx, err := v.Authenticate(t.Context(), token); !errors.Is(err, ward.ErrEnded) || !errors.Is(err, seal.ErrUnauthenticated) {
		t.Fatal(err)
	} else if _, ok := ward.FromContext(ctx); ok {
		t.Fatal("the context says who it is")
	}
}
