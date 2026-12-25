package ward

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/mint"
	"github.com/luminyra/seal/workload"
	"github.com/nats-io/nkeys"
)

// credentials returns a NATS credentials file, whose token is made up.
func credentials(t *testing.T) string {
	t.Helper()
	user, err := nkeys.CreateUser()
	if err != nil {
		t.Fatal(err)
	}
	seed, err := user.Seed()
	if err != nil {
		t.Fatal(err)
	}
	return "-----BEGIN NATS USER JWT-----\ntoken\n------END NATS USER JWT------\n\n" +
		"-----BEGIN USER NKEY SEED-----\n" + string(seed) + "\n------END USER NKEY SEED------\n"
}

// identityOf returns the configuration of the service's identity.
func identityOf(t *testing.T, service string) workload.Config {
	t.Helper()
	ca, err := mint.NewCA("test")
	if err != nil {
		t.Fatal(err)
	}
	pair, err := ca.Issue(mint.Leaf{Hosts: []string{service, workload.ID(workload.DefaultTrustDomain, service)}, TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	return workload.Config{
		Enabled: true, ClientCerts: "require", ReloadInterval: time.Second,
		CertFile: writeFile(t, "cert.pem", string(pair.Cert)), KeyFile: writeFile(t, "key.pem", string(pair.Key)),
		CAFile: writeFile(t, "ca.pem", string(ca.PEM())),
	}
}

// With everything on, a check passes and calls no one: not the database, nor
// NATS, Redis, Consul or the collector, which all are the same listener here.
func TestCheckContactsNoOne(t *testing.T) {
	ln, err := new(net.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	called := make(chan struct{}, 1)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
			select {
			case called <- struct{}{}:
			default:
			}
		}
	}()
	addr := ln.Addr().String()

	cfg := testConfig(t)
	cfg.Database.URL = "postgres://ward@" + addr + "/ward"
	cfg.Redis.URL = "redis://" + addr
	cfg.NATS.URL, cfg.NATS.CredsFile = "nats://"+addr, writeFile(t, "ward.creds", credentials(t))
	cfg.Telemetry.Endpoint, cfg.Telemetry.Insecure, cfg.Telemetry.Logs = addr, true, true
	cfg.Discovery.Enabled, cfg.Discovery.Consul.Addr, cfg.Discovery.Address = true, "http://"+addr, "ward:9090"
	cfg.HTTP.Announce = "ward:8080"
	cfg.Identity = identityOf(t, "ward")
	cfg.Webhooks = []WebhookConfig{{Name: "audit", URL: "https://audit.example.com", Secrets: []string{testSecret}, Enabled: true}}
	if err := Check(t.Context(), cfg); err != nil {
		t.Fatal(err)
	}
	select {
	case <-called:
		t.Fatal("the check called a server")
	case <-time.After(200 * time.Millisecond):
	}
}

func TestCheckReports(t *testing.T) {
	const secret = "SECRET"
	missing := filepath.Join(t.TempDir(), "missing.pem")
	for name, tc := range map[string]struct {
		edit func(*Config)
		want string
	}{
		"signing keys":          {func(c *Config) { c.Tokens.SigningKeys = secret }, "tokens.signing_keys"},
		"encryption keys":       {func(c *Config) { c.Factors.EncryptionKeys = secret }, "key 1"},
		"webhook secret":        {func(c *Config) { c.Webhooks = []WebhookConfig{{Enabled: true, Secrets: []string{secret}}} }, "secret"},
		"database URL":          {func(c *Config) { c.Database.URL = "postgres://ward:pa/" + secret + "@db:x/ward" }, "database.url"},
		"database CA":           {func(c *Config) { c.Database.URL += "?sslmode=verify-full&sslrootcert=" + missing }, missing},
		"NATS URL":              {func(c *Config) { c.NATS.URL = "nats://ward:" + secret + "%zz@nats:4222" }, "nats.url"},
		"no NATS file":          {func(c *Config) { c.NATS.URL, c.NATS.CredsFile = "nats:4222", missing }, "nats.creds_file"},
		"NATS credentials":      {func(c *Config) { c.NATS.URL, c.NATS.CredsFile = "nats:4222", writeFile(t, "x", secret) }, "nats.creds_file"},
		"collector":             {func(c *Config) { c.Telemetry.Endpoint = "collector\x7f:4317" }, "telemetry.otlp_endpoint"},
		"no port":               {func(c *Config) { c.GRPC.Addr = "localhost" }, "grpc.addr"},
		"bad port":              {func(c *Config) { c.HTTP.Addr = ":99999" }, "http.addr"},
		"one port twice":        {func(c *Config) { c.HTTP.Addr = c.Internal.Addr }, "is that of http.addr too"},
		"discovery":             {func(c *Config) { c.Discovery.Enabled, c.Discovery.Address = true, "0.0.0.0:9090" }, "discovery"},
		"HTTP discovery":        {func(c *Config) { c.Discovery.Enabled, c.HTTP.Announce = true, ":8080" }, "http.announce"},
		"no certificate":        {func(c *Config) { c.Identity = identityOf(t, "ward"); c.Identity.CertFile = missing }, missing},
		"another's certificate": {func(c *Config) { c.Identity = identityOf(t, "coffer") }, "coffer"},
	} {
		cfg := testConfig(t)
		tc.edit(&cfg)
		if err := Check(t.Context(), cfg); err == nil || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), secret) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// One check names every problem.
func TestCheckReportsEverything(t *testing.T) {
	cfg := testConfig(t)
	cfg.Tokens.SigningKeys = "nope"
	cfg.HTTP.Addr = "nope"
	cfg.Identity = identityOf(t, "ward")
	if err := os.Remove(cfg.Identity.KeyFile); err != nil {
		t.Fatal(err)
	}
	err := Check(t.Context(), cfg)
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range []string{"tokens.signing_keys", "http.addr", "identity"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("no %s in %v", want, err)
		}
	}
}

// A value that is no TOML may be a secret without its quotation marks.
func TestUnreadableValuesAreNotQuoted(t *testing.T) {
	for _, value := range []string{"SECRET", "1SECRET", "99999999999999999999", "2026-99-99T00:00:00Z", "1e999", "0xSECRET"} {
		_, err := load(t, testTOML(t, "admin_token = "+value+"\n", ""))
		if err == nil || strings.Contains(err.Error(), value) || !strings.Contains(err.Error(), "line 1") {
			t.Errorf("%s: %v", value, err)
		}
	}
}
