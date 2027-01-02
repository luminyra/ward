//go:build integration

package e2e

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/dove/smtp/smtptest"
	"github.com/luminyra/ioc"
	"github.com/luminyra/mint"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/ward/authz"
	"github.com/luminyra/ward/internal/ward"
)

// Until authz.enabled is on, /v1/authz/ says so to whoever asks, whatever
// their token, and the client tells that from a refusal.
func TestAuthzDisabled(t *testing.T) {
	t.Parallel()
	h := start(t)
	c, err := authz.NewClient(h.c.base)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Principals(t.Context(), "token"); !errors.Is(err, authz.ErrDisabled) || errors.Is(err, authz.ErrDenied) {
		t.Fatalf("got %v, want authz.ErrDisabled", err)
	}
	for _, path := range []string{"principals", "identity", ""} {
		r := h.c.do("POST", authz.Prefix+path, nil, "{}")
		if r.status != http.StatusNotFound || r.body["code"] != "NOT_FOUND" || r.body["detail"] != "Principal lookups are off here. Set authz.enabled in ward's configuration to serve them." {
			t.Errorf("%q: %d %v", path, r.status, r.body)
		}
	}
}

// A user's token passes while its session is open, for the organization the
// session is in now and with the roles held now, and tells nothing about the
// people of another app.
func TestUserPrincipals(t *testing.T) {
	t.Parallel()
	h := start(t, "[authz]\nenabled = true")
	app, other := newClient(t, h, "Agents", ""), newClient(t, h, "Other", "")
	call := func(path string, headers map[string]string, body string) map[string]any {
		t.Helper()
		r := h.c.do("POST", path, headers, body)
		if r.status != http.StatusOK {
			t.Fatalf("%s: %d %v", path, r.status, r.body)
		}
		return r.body
	}
	secret := call("/v1/apps/"+app.id+"/secretKeys", admin(), "{}")["secret"].(string)
	backend := map[string]string{"Authorization": "Bearer " + secret}
	account := `{"username":"assistant","passwordHash":"` + bcryptOf(t) + `"}`
	user := call("/v1/apps/"+app.id+"/users", admin(), account)["userId"].(string)
	stranger := call("/v1/apps/"+other.id+"/users", admin(), account)["userId"].(string)
	org := call("/v1/organizations", backend, `{"name":"Team"}`)["organizationId"].(string)
	call("/v1/organizations/"+org+"/members/"+user+":set", backend, `{"roles":["credential_admin"]}`)
	login := call("/v1/sessions:login", backend, `{"identifier":"assistant","password":"`+password+`"}`)
	token := login["accessToken"].(string)

	c, err := authz.NewClient(h.c.base)
	if err != nil {
		t.Fatal(err)
	}
	ask := func(token string) authz.Principals {
		t.Helper()
		p, err := c.Principals(t.Context(), token, user, stranger)
		if err != nil || p.Caller.ID != user || p.Caller.App != app.id || p.Caller.Kind != authz.KindUser || !p.Caller.Active {
			t.Fatalf("%+v %v", p, err)
		}
		if _, known := p.Principals[stranger]; known || len(p.Principals) != 1 {
			t.Fatalf("told of another app's user: %+v", p.Principals)
		}
		return p
	}
	denied := func(token, why string) {
		t.Helper()
		if _, err := c.Principals(t.Context(), token); !errors.Is(err, authz.ErrDenied) {
			t.Fatalf("%s: %v", why, err)
		}
	}
	if p := ask(token); p.Caller.Org != "" {
		t.Fatalf("%+v", p.Caller)
	}
	refreshed := call("/v1/sessions:refresh", backend, `{"refreshToken":"`+login["refreshToken"].(string)+`","organizationId":"`+org+`"}`)
	denied(token, "a token from before the session went to an organization")
	token = refreshed["accessToken"].(string)
	if p := ask(token); p.Caller.Org != org || !p.Caller.Manager || p.Caller.Agent {
		t.Fatalf("%+v", p.Caller)
	}
	call("/v1/users/"+user+":setRoles", backend, `{"roles":["agent"]}`)
	if p := ask(token); p.Caller.Manager || !p.Caller.Agent {
		t.Fatalf("%+v", p.Caller)
	}
	// What is no user's access token is no way in.
	for why, bad := range map[string]string{"a refresh token": refreshed["refreshToken"].(string), "a secret key": secret, "the admin token": testAdminToken} {
		denied(bad, why)
	}
	call("/v1/apps/"+app.id+"/users/"+user+":disable", admin(), "{}")
	denied(token, "a disabled user")
	h.secretsStayOutOfLogs(t, secret, token)
}

// With a service identity, ward serves coffer and atoll, which their
// certificates name, and no other service, whatever token it holds.
func TestAuthzCallers(t *testing.T) {
	t.Parallel()
	ca, err := mint.NewCA("test")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	write := func(name string, data []byte) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	issue := func(service string) mint.KeyPair {
		pair, err := ca.Issue(mint.Leaf{Hosts: []string{service, "127.0.0.1", workload.ID("test.internal", service)}, TTL: time.Hour})
		if err != nil {
			t.Fatal(err)
		}
		return pair
	}
	own := issue("ward")
	mail := smtptest.Start(t)
	cfg := loadConfig(t, issuer, casktest.URL(t, "WARD_TEST_DATABASE_URL"), mail.Addr, "[authz]\nenabled = true",
		"[identity]\nenabled = true\ntrust_domain = \"test.internal\"\nclient_certs = \"optional\"\ncert_file = \""+write("ward.pem", own.Cert)+
			"\"\nkey_file = \""+write("ward-key.pem", own.Key)+"\"\nca_file = \""+write("ca.pem", ca.PEM())+"\"")
	container := ioc.New()
	ward.Register(container, cfg, ward.NewLogger(cfg.Log, &syncBuffer{}))
	svc, err := container.Resolve[*ward.Service]()
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- svc.Run(ctx) }()
	t.Cleanup(func() {
		stop()
		if err := errors.Join(<-done, container.Close(context.Background())); err != nil {
			t.Error(err)
		}
	})
	roots := x509.NewCertPool()
	roots.AppendCertsFromPEM(ca.PEM())
	as := func(service string) *http.Client {
		config := &tls.Config{RootCAs: roots}
		if service != "" {
			pair := issue(service)
			cert, err := tls.X509KeyPair(pair.Cert, pair.Key)
			if err != nil {
				t.Fatal(err)
			}
			config.Certificates = []tls.Certificate{cert}
		}
		transport := &http.Transport{TLSClientConfig: config}
		t.Cleanup(transport.CloseIdleConnections)
		return &http.Client{Transport: transport, Timeout: 10 * time.Second}
	}
	browser := as("")
	var addr net.Addr
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if addr = svc.HTTPAddr(); addr != nil {
			if r, err := browser.Get("https://" + addr.String() + "/readyz"); err == nil {
				_ = r.Body.Close()
				if r.StatusCode == http.StatusOK {
					break
				}
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("ward is not ready")
		}
	}
	base := "https://" + addr.String()
	call := func(path, bearer, body string) map[string]any {
		t.Helper()
		r, _ := http.NewRequestWithContext(t.Context(), http.MethodPost, base+path, bytes.NewBufferString(body))
		r.Header.Set("Authorization", "Bearer "+bearer)
		r.Header.Set("Content-Type", "application/json")
		res, err := browser.Do(r)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		out := map[string]any{}
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d %v %v", path, res.StatusCode, out, err)
		}
		return out
	}
	app := call("/v1/apps", testAdminToken, `{"name":"Agents"}`)["appId"].(string)
	secret := call("/v1/apps/"+app+"/secretKeys", testAdminToken, "{}")["secret"].(string)
	call("/v1/apps/"+app+"/users", testAdminToken, `{"username":"ada","passwordHash":"`+bcryptOf(t)+`"}`)
	token := call("/v1/sessions:login", secret, `{"identifier":"ada","password":"`+password+`"}`)["accessToken"].(string)

	for service, want := range map[string]error{"coffer": nil, "atoll": nil, "lark": authz.ErrDenied, "ward": authz.ErrDenied, "": authz.ErrDenied} {
		c, err := authz.NewClientWith(base, as(service))
		if err != nil {
			t.Fatal(err)
		}
		if p, err := c.Principals(t.Context(), token); !errors.Is(err, want) || want == nil && p.Caller.App != app {
			t.Errorf("%q: %+v %v, want %v", service, p, err, want)
		}
		// Being such a service is not enough: it asks for a user.
		if _, err := c.Principals(t.Context(), "nobody's"); !errors.Is(err, authz.ErrDenied) {
			t.Errorf("%q without a user: %v", service, err)
		}
	}
}
