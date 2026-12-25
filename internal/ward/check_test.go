package ward

import (
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/ioc"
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
		"no NATS file":          {func(c *Config) { c.NATS.URL, c.NATS.CredsFile = "nats:4222", missing }, "nats.creds_file"},
		"NATS credentials":      {func(c *Config) { c.NATS.URL, c.NATS.CredsFile = "nats:4222", writeFile(t, "x", secret) }, "nats.creds_file"},
		"no port":               {func(c *Config) { c.GRPC.Addr = "localhost" }, "grpc.addr"},
		"bad port":              {func(c *Config) { c.HTTP.Addr = ":99999" }, "http.addr"},
		"one port twice":        {func(c *Config) { c.HTTP.Addr = c.Internal.Addr }, "has the port of http.addr"},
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

// The database's password is taken wherever ward takes it: from its own
// setting, from the URL, or from both, of which the setting counts. On its own
// it needs a URL that it can be added to, without which ward does not start.
func TestCheckDatabasePassword(t *testing.T) {
	const secret = "SEC/RET@"
	for name, tc := range map[string]struct {
		url, password string
		ok            bool
	}{
		"in its setting":            {"postgres://ward@db:5432/ward", secret, true},
		"in the URL":                {"postgres://ward:SECRET@db:5432/ward", "", true},
		"in both":                   {"postgres://ward:SECRET@db:5432/ward", secret, true},
		"none":                      {"postgres://ward@db:5432/ward", "", true},
		"in its setting, no user":   {"postgres://db:5432/ward", secret, false},
		"in its setting, not a URL": {"host=db user=ward dbname=ward", secret, false},
	} {
		cfg := testConfig(t)
		cfg.Database.URL, cfg.Database.Password = tc.url, tc.password
		err := Check(t.Context(), cfg)
		if tc.ok && err != nil || !tc.ok && (err == nil || !strings.Contains(err.Error(), "database.password") || strings.Contains(err.Error(), "SEC")) {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// Two listeners are in each other's way on one port of one address, however
// it is written, and an address for all takes the port of each.
func TestCheckListeners(t *testing.T) {
	for _, tc := range []struct {
		a, b  string
		taken bool
	}{
		{"127.0.0.1:9000", "127.0.0.1:9000", true},
		{"127.0.0.1:9000", "localhost:9000", true},
		{"LOCALHOST:9000", "[::ffff:127.0.0.1]:9000", true},
		{"0.0.0.0:9000", ":9000", true},
		{"[::]:9000", "0.0.0.0:9000", true},
		{":9000", "10.0.0.7:9000", true},
		{"[::1]:9000", "0.0.0.0:9000", true},
		{"[::1]:9000", "[0:0:0:0:0:0:0:1]:9000", true},
		{":80", "127.0.0.1:http", true},
		{"ward:9000", "WARD:9000", true},
		{"127.0.0.1:9000", "127.0.0.1:9001", false},
		{"127.0.0.1:9000", "10.0.0.7:9000", false},
		{"127.0.0.1:9000", "[::1]:9000", false},
		{":0", ":0", false},
		{"", "", false},
	} {
		for _, addrs := range [][2]string{{tc.a, tc.b}, {tc.b, tc.a}} {
			cfg := Config{GRPC: GRPCConfig{Addr: addrs[0]}, HTTP: HTTPConfig{Addr: addrs[1]}, Internal: InternalConfig{Disabled: true}}
			err := checkListeners(t.Context(), cfg)
			if (err != nil) != tc.taken || err != nil && !strings.Contains(err.Error(), "http.addr has the port of grpc.addr") {
				t.Errorf("%q and %q: %v", addrs[0], addrs[1], err)
			}
		}
	}
}

// A URL that ward cannot use is refused when the configuration is loaded, by
// ward check as by a start, and not quoted, as it may hold a password.
func TestConfigURLs(t *testing.T) {
	for _, tc := range []struct {
		section, key, value string
		ok                  bool
	}{
		{"nats", "url", "nats://nats:4222", true},
		{"nats", "url", "nats:4222,tls://ward:pw@nats-2:4222", true},
		{"nats", "url", "nats://ward:SECRET%zz@nats:4222", false},
		{"nats", "url", "nats://ward:SECRET@nats:port", false},
		{"nats", "url", "nats://ward:SEC/RET@nats:4222", false},
		{"telemetry", "otlp_endpoint", "collector:4317", true},
		{"telemetry", "otlp_endpoint", "127.0.0.1:4317", true},
		{"telemetry", "otlp_endpoint", "[::1]:4317", true},
		{"telemetry", "otlp_endpoint", "dns:///collector:4317", true},
		{"telemetry", "otlp_endpoint", "unix:///run/collector.sock", true},
		{"telemetry", "otlp_endpoint", "http://collector:4317", false},
		{"telemetry", "otlp_endpoint", "https://user:SECRET@collector:4317", false},
		{"telemetry", "otlp_endpoint", "user:SECRET@collector:4317", false},
		{"telemetry", "otlp_endpoint", "user@SECRET:4317", false},
		{"telemetry", "otlp_endpoint", "dns://user:SECRET@:x:y/collector", false},
		{"telemetry", "otlp_endpoint", "collector:SECRET", false},
		{"telemetry", "otlp_endpoint", "collector:4317/v1/traces", false},
		{"telemetry", "otlp_endpoint", "collector", false},
		{"telemetry", "otlp_endpoint", `SECRET\u007f:4317`, false},
	} {
		_, err := load(t, testTOML(t, "", "\n["+tc.section+"]\n"+tc.key+" = \""+tc.value+"\"\n"))
		if tc.ok {
			if err != nil {
				t.Errorf("%s: %v", tc.value, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), tc.section+"."+tc.key) || !strings.Contains(err.Error(), "must be") ||
			strings.Contains(err.Error(), "SEC") || strings.Contains(err.Error(), "RET") {
			t.Errorf("%s: %v", tc.value, err)
		}
	}
}

// The configuration that ward logs as it starts shows no URL with a password.
func TestLogHidesURLs(t *testing.T) {
	cfg := testConfig(t)
	cfg.Database.URL, cfg.Redis.URL, cfg.NATS.URL = "postgres://ward:SECRET@db/ward", "redis://:SECRET@redis", "nats://ward:SECRET@nats"
	var out strings.Builder
	slog.New(slog.NewTextHandler(&out, nil)).Info("ward starting", slog.Any("config", cfg))
	if strings.Contains(out.String(), "SECRET") || !strings.Contains(out.String(), "config.nats.url=***") {
		t.Error(out.String())
	}
}

// A start says no more of a malformed database URL than a check does.
func TestStartHidesDatabaseURL(t *testing.T) {
	cfg := testConfig(t)
	cfg.Database.URL = "postgres://ward:pa/SECRET@db:x/ward"
	c := ioc.New()
	Register(c, cfg, slog.New(slog.DiscardHandler))
	defer func() { _ = c.Close(t.Context()) }()
	_, err := c.Resolve[*Service]()
	if err == nil || !strings.Contains(err.Error(), "database.url must be") || strings.Contains(err.Error(), "SECRET") {
		t.Error(err)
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
