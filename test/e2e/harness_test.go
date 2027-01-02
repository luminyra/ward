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
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/dove/smtp/smtptest"
	"github.com/luminyra/ioc"
	"github.com/luminyra/ward/internal/ward"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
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
	req.Header.Set("User-Agent", "e2e browser")
	n := c.next.Add(1)
	req.Header.Set("X-Forwarded-For", fmt.Sprintf("198.18.%d.%d", n/250, n%250+1))
	for k, v := range header {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		c.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	out := response{status: resp.StatusCode, header: resp.Header}
	_ = json.Unmarshal(raw, &out.body)
	return out
}

func admin() map[string]string { return map[string]string{"Authorization": "Bearer " + testAdminToken} }

// harness is a running ward with a mail catcher.
type harness struct {
	c    client
	svc  *ward.Service
	mail *smtptest.Server
	logs *syncBuffer
	conn *grpc.ClientConn
}

// start runs ward, with any further settings added to its file.
func start(t *testing.T, settings ...string) *harness {
	t.Helper()
	return startAs(t, issuer, settings...)
}

// startAs runs ward as start does, known at issuerURL.
func startAs(t *testing.T, issuerURL string, settings ...string) *harness {
	t.Helper()
	return startReplica(t, issuerURL, casktest.URL(t, "WARD_TEST_DATABASE_URL"), settings...)
}

func startReplica(t *testing.T, issuerURL, dsn string, settings ...string) *harness {
	t.Helper()
	h := &harness{mail: smtptest.Start(t), logs: &syncBuffer{}}
	cfg := loadConfig(t, issuerURL, dsn, h.mail.Addr, settings...)
	logger := ward.NewLogger(cfg.Log, h.logs)
	container := ioc.New()
	ward.Register(container, cfg, logger)
	svc, err := container.Resolve[*ward.Service]()
	if err != nil {
		t.Fatal(err)
	}
	h.svc = svc
	ctx, stop := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- svc.Run(ctx) }()
	t.Cleanup(func() {
		// The client may have dialed a connection that no request took. The
		// server would wait five seconds for one before it stops.
		http.DefaultClient.CloseIdleConnections()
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
	t.Cleanup(func() {
		if err := h.conn.Close(); err != nil {
			t.Error(err)
		}
	})
	return h
}

// loadConfig reads the configuration of a ward known at issuerURL, with any
// further settings added to its file.
func loadConfig(t *testing.T, issuerURL, dsn, smtpAddr string, settings ...string) ward.Config {
	t.Helper()
	// The configuration file ward would read, with the defaults for
	// everything else.
	config := filepath.Join(t.TempDir(), "ward.toml")
	// Settings at the top level go before the tables, as TOML wants, and
	// the tables of the settings after them.
	var root, tables strings.Builder
	for _, s := range settings {
		if strings.HasPrefix(strings.TrimSpace(s), "[") {
			tables.WriteString("\n" + s + "\n")
		} else {
			root.WriteString(s + "\n")
		}
	}
	doc := root.String() + fmt.Sprintf(`
issuer = %q
admin_token = %q

[database]
url = %q

[http]
addr = "127.0.0.1:0"
trusted_proxies = ["127.0.0.0/8"]

[grpc]
addr = "127.0.0.1:0"

[internal]
addr = "127.0.0.1:0"

[tokens]
signing_keys = """
%s
"""
refresh_ttl = "1h"
session_ttl = "24h"
refresh_reuse_grace = "1s"

[smtp]
addr = %q
security = "none"
from = "Shop <no-reply@example.test>"

[log]
level = "debug"
`, issuerURL, testAdminToken, dsn, strings.TrimSpace(signingKey(t)), smtpAddr) + tables.String()
	if err := os.WriteFile(config, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := ward.LoadConfig([]string{"-config", config}, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	return cfg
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

// logRecords returns the JSON log records that match.
func (h *harness) logRecords(t *testing.T, match func(map[string]any) bool) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.Lines(h.logs.String()) {
		var r map[string]any
		if err := json.Unmarshal([]byte(line), &r); err != nil {
			t.Fatalf("a log line is not JSON: %q", line)
		}
		if match(r) {
			out = append(out, r)
		}
	}
	return out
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

func waitReady(t *testing.T, p *ward.Service, done <-chan error) string {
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
			req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, base+"/readyz", nil)
			if err != nil {
				t.Fatal(err)
			}
			if resp, err := http.DefaultClient.Do(req); err == nil {
				_ = resp.Body.Close()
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

// waitMail waits for a message to the address whose subject contains
// subject, and returns it.
func (h *harness) waitMail(t *testing.T, to, subject string) smtptest.Message {
	t.Helper()
	deadline := time.After(15 * time.Second)
	for {
		for _, m := range h.mail.Messages() {
			if len(m.To) == 1 && m.To[0] == to && strings.Contains(m.Subject, subject) {
				return m
			}
		}
		select {
		case <-h.mail.Arrived():
		case <-deadline:
			t.Fatalf("no mail %q to %s; got %+v", subject, to, h.mail.Messages())
		}
	}
}

var linkPattern = regexp.MustCompile(`https://\S+`)

// linkToken returns the token of the link in m.
func linkToken(t *testing.T, m smtptest.Message, page string) string {
	t.Helper()
	link := linkPattern.FindString(m.Text)
	u, err := url.Parse(link)
	if err != nil || !strings.HasPrefix(link, page+"?") || u.Query().Get("token") == "" {
		t.Fatalf("no link to %s in %q", page, m.Text)
	}
	return u.Query().Get("token")
}

// reason returns the ErrorInfo reason of a problem response.
func reason(r response) string {
	details, _ := r.body["details"].([]any)
	for _, d := range details {
		if info, ok := d.(map[string]any); ok {
			if s, ok := info["reason"].(string); ok {
				return s
			}
		}
	}
	return ""
}

// cookie returns the named cookie a response sets, or nil.
func cookie(r response, name string) *http.Cookie {
	for _, c := range (&http.Response{Header: r.header}).Cookies() {
		if c.Name == name {
			return c
		}
	}
	return nil
}
