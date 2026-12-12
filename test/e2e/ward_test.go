//go:build integration

package e2e

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ioc"
	appv1 "github.com/luminyra/ward/api/gen/go/ward/app/v1"
	userv1 "github.com/luminyra/ward/api/gen/go/ward/user/v1"
	"github.com/luminyra/ward/internal/adapter/mail/mailtest"
	"github.com/luminyra/ward/internal/bootstrap"
	"github.com/luminyra/ward/internal/infrastructure/database/dbtest"
	"github.com/luminyra/ward/internal/port/rpc"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

const (
	testAdminToken = "integration-operator-token-0123456789"
	password       = "correct horse battery"
	appOrigin      = "https://app.example.com"
	issuer         = "https://auth.example.test"
)

// syncBuffer lets the test read logs that the server writes concurrently.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

type client struct {
	t    *testing.T
	base string
	// next numbers the X-Forwarded-For address each request claims, so
	// that the per-address rate limit sees many clients.
	next *atomic.Uint32
}

type response struct {
	status int
	header http.Header
	body   map[string]any
}

func (c client) do(method, path string, header map[string]string, body string) response {
	c.t.Helper()
	req, err := http.NewRequestWithContext(c.t.Context(), method, c.base+path, strings.NewReader(body))
	if err != nil {
		c.t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	n := c.next.Add(1)
	req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.18.%d.%d", n/250, n%250+1))
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	out := response{status: resp.StatusCode, header: resp.Header}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

func admin() map[string]string { return map[string]string{"Authorization": "Bearer " + testAdminToken} }

// harness is a running ward with a mail catcher.
type harness struct {
	c    client
	svc  *bootstrap.Service
	mail *mailtest.Server
	logs *syncBuffer
	conn *grpc.ClientConn
}

func start(t *testing.T) *harness {
	t.Helper()
	h := &harness{mail: mailtest.Start(t), logs: &syncBuffer{}}
	logger := slog.New(slog.NewJSONHandler(h.logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	container := ioc.New()
	bootstrap.Register(container, bootstrap.Config{
		DatabaseURL: dbtest.URL(t), AdminToken: testAdminToken, Issuer: issuer, SigningKeys: signingKey(t),
		AccessTokenTTL: 15 * time.Minute, RefreshTokenTTL: time.Hour, SessionTTL: 24 * time.Hour,
		SMTPAddr: h.mail.Addr, SMTPSecurity: "none", SMTPFrom: "Shop <no-reply@example.test>",
		TrustedProxies: []string{"127.0.0.0/8"}, GRPCAddr: "127.0.0.1:0", HTTPAddr: "127.0.0.1:0",
	}, logger)
	svc, err := container.Resolve[*bootstrap.Service]()
	if err != nil {
		t.Fatal(err)
	}
	h.svc = svc
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- svc.Run(ctx) }()
	t.Cleanup(func() {
		stop()
		if err := <-done; err != nil {
			t.Errorf("shutdown: %v", err)
		}
		if err := container.Close(context.Background()); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	h.c = client{t: t, base: waitReady(t, svc, done), next: &atomic.Uint32{}}
	h.conn, err = grpc.NewClient(svc.GRPCAddr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { h.conn.Close() })
	return h
}

// signingKey returns a fresh PEM P-256 key.
func signingKey(t *testing.T) string {
	t.Helper()
	key, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// secretsStayOutOfLogs fails if any value reached the logs.
func (h *harness) secretsStayOutOfLogs(t *testing.T, values ...string) {
	t.Helper()
	for _, v := range values {
		if v != "" && strings.Contains(h.logs.String(), v) {
			t.Fatal("a secret reached the logs")
		}
	}
}

func TestWardOverHTTPAndGRPC(t *testing.T) {
	h := start(t)
	c := h.c
	// The operator sets up an app.
	if r := c.do("POST", "/v1/apps", nil, `{"name":"Shop"}`); r.status != http.StatusUnauthorized {
		t.Fatalf("anonymous create: %d", r.status)
	}
	if r := c.do("POST", "/v1/apps", admin(), `{"name":"  "}`); r.status != http.StatusBadRequest {
		t.Fatalf("blank name: %d %v", r.status, r.body)
	}
	created := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`)
	appID, _ := created.body["appId"].(string)
	if created.status != http.StatusOK || !isUUID(appID) {
		t.Fatalf("create: %d %v", created.status, created.body)
	}
	if r := c.do("POST", "/v1/apps/"+appID+":setAllowedOrigins", admin(), `{"allowedOrigins":["http://app.example.com"]}`); r.status != http.StatusBadRequest {
		t.Fatalf("insecure origin: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/apps/"+appID+":setAllowedOrigins", admin(), `{"allowedOrigins":["https://APP.example.com"]}`); r.status != http.StatusOK ||
		r.body["allowedOrigins"].([]any)[0] != appOrigin {
		t.Fatalf("set origins: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/apps/"+appID, admin(), ""); r.status != http.StatusOK || r.body["name"] != "Shop" {
		t.Fatalf("get: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/apps", admin(), ""); r.status != http.StatusOK || len(r.body["apps"].([]any)) != 1 {
		t.Fatalf("list: %d %v", r.status, r.body)
	}
	for _, path := range []string{"/v1/apps/" + uuid.NewV7().String(), "/v1/apps/nope/secretKeys"} {
		if r := c.do("GET", path, admin(), ""); r.status != http.StatusNotFound {
			t.Fatalf("GET %s: %d", path, r.status)
		}
	}
	issued := c.do("POST", "/v1/apps/"+appID+"/secretKeys", admin(), `{}`)
	secret, _ := issued.body["secret"].(string)
	keyID, _ := issued.body["secretKey"].(map[string]any)["keyId"].(string)
	if issued.status != http.StatusOK || !strings.HasPrefix(secret, "sk_") || keyID == "" {
		t.Fatalf("issue key: %d %v", issued.status, issued.body)
	}

	// A browser on an allowed origin registers.
	browser := map[string]string{"Origin": appOrigin, rpc.AppHeader: appID}
	preflight := c.do("OPTIONS", "/v1/users:register", map[string]string{"Origin": appOrigin, "Access-Control-Request-Method": "POST"}, "")
	if preflight.status != http.StatusNoContent || preflight.header.Get("Access-Control-Allow-Origin") != appOrigin {
		t.Fatalf("preflight: %d %v", preflight.status, preflight.header)
	}
	body := `{"email":"ada@example.test","password":"` + password + `","displayName":"Ada"}`
	for _, b := range []string{body, strings.Replace(body, "ada@", "ADA@", 1)} {
		if r := c.do("POST", "/v1/users:register", browser, b); r.status != http.StatusOK || len(r.body) != 0 ||
			r.header.Get("Access-Control-Allow-Origin") != appOrigin {
			t.Fatalf("register (a duplicate must look the same): %d %v %v", r.status, r.body, r.header)
		}
	}
	for name, tc := range map[string]struct {
		header map[string]string
		body   string
		status int
	}{
		"other origin":     {map[string]string{"Origin": "https://evil.example.com", rpc.AppHeader: appID}, body, http.StatusForbidden},
		"invalid fields":   {browser, `{"email":"nope","password":"short"}`, http.StatusBadRequest},
		"no app":           {nil, body, http.StatusBadRequest},
		"unknown app":      {map[string]string{rpc.AppHeader: uuid.NewV7().String()}, body, http.StatusBadRequest},
		"browser as admin": {browser, `{"name":"x"}`, http.StatusUnauthorized},
	} {
		path := "/v1/users:register"
		if name == "browser as admin" {
			path = "/v1/apps"
		}
		if r := c.do("POST", path, tc.header, tc.body); r.status != tc.status {
			t.Errorf("%s: got %d %v, want %d", name, r.status, r.body, tc.status)
		}
	}

	// The app's backend registers over HTTP and native gRPC.
	if r := c.do("POST", "/v1/users:register", map[string]string{"Authorization": "Bearer " + secret}, strings.Replace(body, "ada@", "bob@", 1)); r.status != http.StatusOK {
		t.Fatalf("backend over HTTP: %d %v", r.status, r.body)
	}
	conn := h.conn
	backend := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+secret)
	registration := userv1.NewRegistrationServiceClient(conn)
	if _, err := registration.Register(backend, &userv1.RegisterRequest{Email: "grace@example.test", Password: password}); err != nil {
		t.Fatalf("backend over gRPC: %v", err)
	}
	adminClient := appv1.NewAppAdminServiceClient(conn)
	if _, err := adminClient.ListApps(backend, &appv1.ListAppsRequest{}); status.Code(err) != codes.PermissionDenied {
		t.Fatalf("a backend key administered apps: %v", err)
	}

	// The operator revokes the key, and it stops working at once.
	if r := c.do("POST", "/v1/apps/"+appID+"/secretKeys/"+keyID+":revoke", admin(), `{}`); r.status != http.StatusOK || r.body["revokeTime"] == nil {
		t.Fatalf("revoke: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/apps/"+appID+"/secretKeys/not-a-uuid:revoke", admin(), `{}`); r.status != http.StatusNotFound {
		t.Fatalf("revoke unknown key: %d", r.status)
	}
	if r := c.do("GET", "/v1/apps/"+appID+"/secretKeys", admin(), ""); r.status != http.StatusOK || len(r.body["secretKeys"].([]any)) != 1 {
		t.Fatalf("list keys: %d %v", r.status, r.body)
	}
	if _, err := registration.Register(backend, &userv1.RegisterRequest{Email: "eve@example.test", Password: password}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("a revoked key still works: %v", err)
	}

	// The owner of the duplicate address hears about the attempt.
	h.waitMail(t, "ADA@example.test", "Sign-up attempt for Shop")
	h.secretsStayOutOfLogs(t, password, secret, testAdminToken)
}

func waitReady(t *testing.T, p *bootstrap.Service, done <-chan error) string {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case err := <-done:
			t.Fatalf("ward exited during startup: %v", err)
		default:
		}
		if addr := p.HTTPAddr(); addr != nil {
			base := "http://" + addr.String()
			if resp, err := http.Get(base + "/readyz"); err == nil {
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					return base
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("ward did not become ready")
	return ""
}

func isUUID(s string) bool {
	_, err := uuid.Parse(s)
	return err == nil
}
