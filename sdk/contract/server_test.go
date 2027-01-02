//go:build integration

// Package contract runs the user SDKs against a real ward.
package contract

import (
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
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ioc"
	"github.com/luminyra/ward/internal/ward"
)

const (
	adminToken = "integration-operator-token-0123456789"
	origin     = "https://app.example.com"
)

// commands run the tests of one language, which skip themselves without WARD_URL.
var commands = map[string][]string{
	"typescript": {"../typescript", "sh", "-c", "npm run build && node --test test/server.test.mjs"},
	"kotlin":     {"../kotlin", "gradle", "--console=plain", "jvmTest", "--rerun", "--tests", "*ServerTest"},
	"swift":      {"../..", "swift", "test", "--filter", "againstWard"},
}

// TestClients runs the languages of WARD_CLIENTS, such as "typescript kotlin swift".
// contract.sh sets it up.
// With "serve:file" it writes how to reach ward into the file and waits until
// the file is gone, for a client on another machine.
func TestClients(t *testing.T) {
	languages := strings.Fields(os.Getenv("WARD_CLIENTS"))
	if len(languages) == 0 {
		t.Skip("WARD_CLIENTS is not set")
	}
	base := start(t)
	app, _ := post(t, base+"/v1/apps", `{"name":"Shop"}`)["appId"].(string)
	post(t, base+"/v1/apps/"+app+":setAllowedOrigins", `{"allowedOrigins":["`+origin+`"]}`)
	post(t, base+"/v1/apps/"+app+":setSignUp", `{"identifiers":["username"]}`)
	post(t, base+"/v1/apps/"+app+":setDeviceLogin", `{"enabled":true}`)
	env := []string{"WARD_URL=" + base, "WARD_APP_ID=" + app, "WARD_ORIGIN=" + origin}
	for _, language := range languages {
		if file, ok := strings.CutPrefix(language, "serve:"); ok {
			if err := os.WriteFile(file, []byte(strings.Join(env, "\n")), 0o600); err != nil {
				t.Fatal(err)
			}
			for err := error(nil); err == nil && t.Context().Err() == nil; _, err = os.Stat(file) {
				time.Sleep(time.Second)
			}
			continue
		}
		command, ok := commands[language]
		if !ok {
			t.Fatalf("no client in %q", language)
		}
		t.Run(language, func(t *testing.T) {
			cmd := exec.CommandContext(t.Context(), command[1], command[2:]...)
			cmd.Dir = command[0]
			cmd.Env = append(os.Environ(), env...)
			out, err := cmd.CombinedOutput()
			t.Logf("%s", out)
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}

func post(t *testing.T, url, body string) map[string]any {
	t.Helper()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url, strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+adminToken)
	req.Header.Set("Content-Type", "application/json")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d %v %v", url, resp.StatusCode, out, err)
	}
	return out
}

// start runs ward on a free loopback port and returns its address.
func start(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(t.TempDir(), "ward.toml")
	if err := os.WriteFile(config, fmt.Appendf(nil, `
issuer = "https://auth.example.test"
admin_token = %q

[database]
url = %q

[http]
addr = "127.0.0.1:0"

[grpc]
addr = "127.0.0.1:0"

[internal]
addr = "127.0.0.1:0"

[tokens]
signing_keys = """
%s"""

[smtp]
addr = "127.0.0.1:1"
security = "none"
from = "Shop <no-reply@example.test>"
`, adminToken, casktest.URL(t, "WARD_TEST_DATABASE_URL"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := ward.LoadConfig([]string{"-config", config}, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	container := ioc.New()
	ward.Register(container, cfg, ward.NewLogger(cfg.Log, io.Discard))
	svc, err := container.Resolve[*ward.Service]()
	if err != nil {
		t.Fatal(err)
	}
	ctx, stop := context.WithCancel(context.WithoutCancel(t.Context()))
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
		if err := container.Close(context.WithoutCancel(ctx)); err != nil {
			t.Errorf("close: %v", err)
		}
	})
	for range 750 {
		select {
		case err := <-done:
			done <- err
			t.Fatalf("ward exited during startup: %v", err)
		case <-time.After(20 * time.Millisecond):
		}
		addr := svc.HTTPAddr()
		if addr == nil {
			continue
		}
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, "http://"+addr.String()+"/readyz", nil)
		if err != nil {
			t.Fatal(err)
		}
		if resp, err := http.DefaultClient.Do(req); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return "http://" + addr.String()
			}
		}
	}
	t.Fatal("ward did not become ready")
	return ""
}
