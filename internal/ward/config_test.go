package ward

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/conf"
	"github.com/luminyra/resil"
	"github.com/luminyra/sl"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/app"
)

// testKey returns a PEM Ed25519 signing key.
func testKey(t *testing.T) string {
	t.Helper()
	_, key, _ := ed25519.GenerateKey(rand.Reader)
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}))
}

// writeFile writes body to a new file and returns its path.
func writeFile(t *testing.T, name, body string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

// testTOML returns a configuration file with every required setting, and
// listeners that pick free ports. root holds settings at the top level,
// which TOML takes only before the first table, and tables holds tables
// added after the others.
func testTOML(t *testing.T, root, tables string) string {
	t.Helper()
	return root + fmt.Sprintf(`
issuer = "https://auth.example.test"

[database]
url = "postgres://ward@127.0.0.1:1/ward"

[http]
addr = "127.0.0.1:0"

[grpc]
addr = "127.0.0.1:0"

[tokens]
signing_keys = %s

[smtp]
addr = "127.0.0.1:1"
security = "none"
from = "no-reply@example.test"
`, pemString(testKey(t))) + tables
}

// pemString writes a PEM block as a TOML multi-line literal string.
func pemString(pem string) string {
	return "'''\n" + strings.TrimSpace(pem) + "\n'''"
}

// load loads the configuration file doc.
func load(t *testing.T, doc string) (Config, error) {
	t.Helper()
	return LoadConfig([]string{"-config", writeFile(t, "ward.toml", doc)}, noEnv)
}

// noEnv is an empty environment.
func noEnv(string) (string, bool) { return "", false }

// env is an environment of vars.
func env(vars map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) {
		v, ok := vars[name]
		return v, ok
	}
}

// testConfig returns the defaults with every required setting filled in.
func testConfig(t *testing.T) Config {
	t.Helper()
	cfg, err := load(t, testTOML(t, "", ""))
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func TestLoadConfigDefaults(t *testing.T) {
	cfg := testConfig(t)
	if cfg.AdminToken != "" || cfg.Tokens.AccessTTL != 15*time.Minute || cfg.Tokens.RefreshTTL != 30*24*time.Hour ||
		cfg.Tokens.SessionTTL != 90*24*time.Hour || cfg.SMTP.Timeout != 30*time.Second ||
		cfg.RateLimits.ClientIP != (resil.LimiterConfig{Rate: 60, Per: time.Minute, Burst: 30}) || cfg.RateLimits.MaxKeys != 100_000 ||
		cfg.RateLimits.Login != (LoginLimitConfig{PerSource: resil.LimiterConfig{Rate: 10, Per: time.Hour, Burst: 10}, PerAccount: resil.LimiterConfig{Rate: 50, Per: time.Hour, Burst: 50}}) ||
		cfg.RateLimits.Mail != (MailLimitConfig{PerSource: resil.LimiterConfig{Rate: 5, Per: time.Hour, Burst: 3}, PerAccount: resil.LimiterConfig{Rate: 10, Per: time.Hour, Burst: 6}}) ||
		cfg.Tokens.RefreshReuseGrace != 10*time.Second ||
		cfg.AuthCache != (AuthCacheConfig{TTL: 30 * time.Second, SecretKeyTTL: 5 * time.Second, Capacity: 10_000}) ||
		cfg.Log.Level != slog.LevelInfo || cfg.Log.Format != sl.JSON || cfg.Telemetry.Endpoint != "" || cfg.Telemetry.SampleRatio == nil || *cfg.Telemetry.SampleRatio != 1 ||
		cfg.Database.MaxOpenConns != 20 || len(cfg.HTTP.TrustedProxies) != 0 ||
		cfg.Redis.URL != "" || cfg.Internal != (InternalConfig{Addr: ":9100"}) || !cfg.AccessLog {
		t.Fatalf("defaults: %+v", cfg)
	}
}

func TestLoadConfigFromFile(t *testing.T) {
	doc := strings.Replace(testTOML(t, `admin_token = "`+strings.Repeat("x", 32)+`"
access_log = false
`, `
[rate_limits.mail]
per_source = "2/1h burst=2"

[log]
level = "debug"
format = "text"

[telemetry]
otlp_endpoint = "collector:4317"
trace_sample_ratio = 0.25

[redis]
url = "rediss://:secret@redis.internal:6380/1"

[internal]
disabled = true
`), "[http]\naddr = \"127.0.0.1:0\"\n", `[http]
addr = ":8081"
trusted_proxies = ["10.0.0.0/8", "192.168.1.7/32"]
`, 1)
	cfg, err := load(t, doc)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.AdminToken == "" || cfg.HTTP.Addr != ":8081" || len(cfg.HTTP.TrustedProxies) != 2 ||
		cfg.RateLimits.Mail.PerSource != (resil.LimiterConfig{Rate: 2, Per: time.Hour, Burst: 2}) || cfg.Log.Level != slog.LevelDebug ||
		cfg.Log.Format != sl.Text || cfg.Telemetry.Endpoint != "collector:4317" || cfg.Telemetry.SampleRatio == nil || *cfg.Telemetry.SampleRatio != 0.25 ||
		cfg.Redis.URL != "rediss://:secret@redis.internal:6380/1" || !cfg.Internal.Disabled || cfg.AccessLog {
		t.Fatalf("from the file: %+v", cfg)
	}
	for name, doc := range map[string]string{
		"misspelled key":    "[smtp]\nadress = \"x\"\n", //nolint:misspell // the misspelling is the test
		"bad duration":      "[tokens]\naccess_ttl = \"soon\"\n",
		"bad rate limit":    "[rate_limits.login]\nper_account = \"often\"\n",
		"one login limit":   "[rate_limits]\nlogin = \"10/1h burst=10\"\n",
		"bad log level":     "[log]\nlevel = \"loud\"\n",
		"bad trusted proxy": "[http]\ntrusted_proxies = [\"nope\"]\n",
		"missing every key": "",
	} {
		if _, err := load(t, strings.ReplaceAll(doc, `\n`, "\n")); err == nil {
			t.Errorf("%s: the file was accepted", name)
		}
	}
	if _, err := LoadConfig([]string{"-config", filepath.Join(t.TempDir(), "missing.toml")}, noEnv); err == nil {
		t.Error("a missing file was accepted")
	}
	if _, err := LoadConfig([]string{"-h"}, noEnv); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("-h: %v", err)
	}
}

// WARD_ variables override the file, which WARD_CONFIG may name, a secret
// may come from the file its _FILE variable names, and ${} references in the
// file are filled in from the environment.
func TestLoadConfigFromTheEnvironment(t *testing.T) {
	doc := strings.Replace(testTOML(t, "", ""), `security = "none"`, `security = "none"`+"\nusername = \"${WARD_TEST_USER}\"", 1)
	path := writeFile(t, "ward.toml", strings.Replace(doc, `issuer = "https://auth.example.test"`, `issuer = "https://file.example.test"`, 1))
	token := writeFile(t, "admin-token", strings.Repeat("a", 40)+"\n")
	cfg, err := LoadConfig(nil, env(map[string]string{
		"WARD_TEST_USER":        "ward",
		"WARD_CONFIG":           path,
		"WARD_ISSUER":           "https://env.example.test",
		"WARD_HTTP_ADDR":        ":1",
		"WARD_ADMIN_TOKEN_FILE": token,
		"WARD_NATS_URL":         "nats://nats:4222",
		"WARD_REDIS_URL":        "redis://redis:6379/1",
		"WARD_DATABASE_URL":     "postgres://env@db/ward",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Issuer != "https://env.example.test" || cfg.HTTP.Addr != ":1" || cfg.SMTP.Username != "ward" ||
		cfg.AdminToken != strings.Repeat("a", 40) || cfg.NATS.URL != "nats://nats:4222" || cfg.NATS.Stream != "WARD_EVENTS" ||
		cfg.NATS.SubjectPrefix != "ward.events" || cfg.Redis.URL != "redis://redis:6379/1" || cfg.Database.URL != "postgres://env@db/ward" {
		t.Fatalf("got %+v", cfg)
	}
	if _, err := LoadConfig(nil, noEnv); err == nil || !strings.Contains(err.Error(), "issuer (required)") {
		t.Fatalf("without a file: %v", err)
	}
}

// With WARD_CONSUL_KEY, the Consul key is read before the file, and its
// changes reload the configuration. The first source is retiredVariable.
func TestProgramReadsConsul(t *testing.T) {
	p, triggers := Program(noEnv)
	if len(p.Sources) != 1 || len(triggers) != 0 || !p.Env || p.Name != "ward" {
		t.Fatalf("without Consul: %+v, %d triggers", p, len(triggers))
	}
	p, triggers = Program(env(map[string]string{
		"WARD_CONSUL_KEY": "ward/config", "WARD_CONSUL_ADDR": "http://consul:8500", "WARD_CONSUL_TOKEN": "t",
		"WARD_COFFER_ORIGIN": "retired",
	}))
	if len(p.Sources) != 2 || len(triggers) != 1 {
		t.Fatalf("with Consul: %d sources, %d triggers", len(p.Sources), len(triggers))
	}
	if err := p.Sources[0](&Config{}); !errors.Is(err, errCofferOrigin) {
		t.Fatalf("expected retired variable check before Consul, got %v", err)
	}
	if p, _ := Program(nil); p.Lookup == nil {
		t.Fatal("no environment")
	}
}

// WatchConfig reloads the file: a change of webhooks or admin_token is
// taken, one of another section waits for a restart.
func TestWatchConfigReloads(t *testing.T) {
	path := writeFile(t, "ward.toml", testTOML(t, "", ""))
	live, err := WatchConfig([]string{"-config", path}, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	var changed *Config
	var problems []error
	live.OnChange(func(_, next *Config) { changed = next })
	live.OnError(func(err error) { problems = append(problems, err) })
	doc := strings.Replace(testTOML(t, `admin_token = "`+strings.Repeat("b", 40)+`"`, `
[[webhooks]]
name = "audit"
url = "https://audit.example.com/ward"
secrets = ["whsec_c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"]
event_types = ["user.*"]
enabled = true
`), `addr = "127.0.0.1:0"`, `addr = "127.0.0.1:1"`, 1)
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := live.Reload(); err != nil {
		t.Fatal(err)
	}
	if changed == nil || changed.AdminToken != strings.Repeat("b", 40) || len(changed.Webhooks) != 1 || changed.HTTP.Addr != "127.0.0.1:0" {
		t.Fatalf("got %+v", changed)
	}
	if len(problems) == 0 || !errors.Is(errors.Join(problems...), conf.ErrRestart) {
		t.Fatalf("the restart was not reported: %v", problems)
	}
}

// The operator's enabled webhooks are checked one by one, and their names
// must differ. Those not enabled are neither checked nor posted to.
func TestConfigWebhooks(t *testing.T) {
	cfg, err := load(t, testTOML(t, "", `
[[webhooks]]
name = "audit"
url = "https://audit.example.com/ward"
secrets = ["whsec_c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0", "whsec_b2xkb2xkb2xkb2xkb2xkb2xkb2xkb2xk"]
apps = ["0193c3b0-0000-7000-8000-000000000001"]
event_types = ["user.*", "session.ended"]
enabled = true

[[webhooks]]
name = "plain"
url = "http://hooks.internal/ward"
secrets = ["whsec_c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"]
enabled = true

[[webhooks]]
name = "Stale Name"
url = "ftp://stale"
secrets = ["whsec_c2hvcnQ="]
apps = ["shop"]
event_types = ["user.*.x"]

[[webhooks]]
name = "audit"
url = "https://audit.example.com/old"
enabled = false
`))
	if err != nil {
		t.Fatal(err)
	}
	static, err := cfg.staticWebhooks()
	if err != nil || len(static) != 2 || static[0].Name != "audit" || len(static[0].Secrets) != 2 || len(static[0].Apps) != 1 ||
		!slices.Equal(static[0].EventTypes, []string{"user.*", "session.ended"}) || static[1].Name != "plain" || len(static[1].Apps) != 0 {
		t.Fatalf("got %+v, %v", static, err)
	}
	if v := cfg.LogValue().String(); strings.Contains(v, "whsec_") {
		t.Fatalf("a webhook secret is logged: %s", v)
	}
	_, err = load(t, testTOML(t, "", `
[[webhooks]]
name = "Bad Name"
url = "http://example.com/hook"
secrets = ["nope"]
apps = ["shop"]
event_types = ["user.*.x"]
enabled = true

[[webhooks]]
name = "twice"
url = "https://a.example.com"
enabled = true

[[webhooks]]
name = "twice"
url = "https://b.example.com"
secrets = ["whsec_c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"]
enabled = true

[[webhooks]]
name = "short"
url = "https://c.example.com"
secrets = ["whsec_c2hvcnQ="]
enabled = true

[nats]
stream = "bad stream"
subject_prefix = "ward.>"
max_age = "1s"
`))
	if err == nil {
		t.Fatal("bad webhooks loaded")
	}
	for _, want := range []string{
		"webhooks[0].name", "webhooks[0].url", "webhooks[0].secrets", "webhooks[0].apps", "webhooks[0].event_types",
		"webhooks[1].secrets", "webhooks[3].secrets", "names twice twice", "nats.stream", "nats.subject_prefix", "nats.max_age",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("no problem says %q:\n%v", want, err)
		}
	}
	if _, err := (WebhookConfig{Secrets: []string{"nope"}}).static(); err == nil {
		t.Error("a bad secret was taken")
	}
	if _, err := (WebhookConfig{Apps: []string{"shop"}}).static(); err == nil {
		t.Error("a bad app was taken")
	}
	if _, err := (Config{Webhooks: []WebhookConfig{{Apps: []string{"shop"}, Enabled: true}}}).staticWebhooks(); err == nil {
		t.Error("a bad webhook was taken")
	}
}

// The shipped example, its secrets filled in as deploy/dev.sh fills them,
// loads, and matches the defaults it documents, but for counting in the Redis
// that Compose runs.
func TestShippedConfigLoads(t *testing.T) {
	shipped, err := os.ReadFile("../../deploy/ward.toml")
	if err != nil {
		t.Fatal(err)
	}
	doc := strings.Replace(string(shipped), `signing_keys = ""`, "signing_keys = "+pemString(testKey(t)), 1)
	cfg, err := load(t, doc)
	if err != nil {
		t.Fatal(err)
	}
	defaults := testConfig(t)
	if cfg.Tokens.AccessTTL != defaults.Tokens.AccessTTL || cfg.Tokens.RefreshReuseGrace != defaults.Tokens.RefreshReuseGrace || cfg.RateLimits != defaults.RateLimits || cfg.AuthCache != defaults.AuthCache ||
		cfg.Database != (cask.PoolConfig{URL: cfg.Database.URL, MaxOpenConns: 20, MaxIdleConns: 10, ConnMaxLifetime: 30 * time.Minute}) ||
		cfg.SMTP.Timeout != defaults.SMTP.Timeout || !reflect.DeepEqual(cfg.Telemetry, defaults.Telemetry) || cfg.Log != defaults.Log ||
		cfg.Redis.URL != "redis://redis:6379/0" || cfg.Internal != defaults.Internal || cfg.AccessLog != defaults.AccessLog {
		t.Fatalf("deploy/ward.toml differs from the defaults: %+v", cfg)
	}
}

// Config checks what cuts across sections; every problem is reported.
func TestConfigReportsEveryProblem(t *testing.T) {
	cfg := Config{
		AdminToken: "sk_" + strings.Repeat("x", 40), Issuer: "auth.example.test",
		Tokens:    TokenConfig{AccessTTL: 48 * time.Hour, RefreshTTL: time.Hour, SessionTTL: time.Minute, RefreshReuseGrace: 2 * time.Minute},
		AuthCache: AuthCacheConfig{TTL: 10 * time.Minute, SecretKeyTTL: 11 * time.Minute},
		Passwords: PasswordConfig{BreachCheckURL: "api.pwnedpasswords.com/range"},
		WeChat:    WeChatConfig{OpenURL: "http://open.weixin.qq.com", APIURL: "https://api.example.test/?x=1"},
	}
	ve, ok := errors.AsType[*veto.Error](cfg.Validate())
	if !ok {
		t.Fatal("an invalid configuration passed")
	}
	var fields []string
	for _, v := range ve.Violations {
		fields = append(fields, v.Field)
	}
	for _, want := range []string{"issuer", "admin_token", "tokens.access_ttl", "tokens.session_ttl", "tokens.refresh_reuse_grace", "rate_limits.max_keys",
		"auth_cache.ttl", "auth_cache.secret_key_ttl", "auth_cache.capacity", "passwords.breach_check_url",
		"wechat.open_url", "wechat.api_url", "wechat.timeout"} {
		if !slices.Contains(fields, want) {
			t.Errorf("no violation for %s in %v", want, fields)
		}
	}
	if err := adminToken("too-short"); err == nil {
		t.Fatal("a short admin token was accepted")
	}
}

func TestLookDomain(t *testing.T) {
	for _, tc := range []struct {
		issuer, domain string
		ok             bool
	}{
		{"https://auth.example.com", "", true},
		{"https://auth.example.com", "example.com", true},
		{"https://Auth.Example.com:8443/ward", "example.com", true},
		{"https://auth.example.com", "auth.example.com", true},
		{"https://auth.example.com", "www.example.com", false},
		{"https://auth.example.com", "ample.com", false},
		{"https://auth.example.com", "com", false},
		{"https://auth.example.com", ".example.com", false},
		{"https://auth.example.com", "example.com; Secure", false},
		{"https://auth.example.com", "https://example.com", false},
		{"http://localhost:8080", "localhost", false},
		{"http://192.168.1.10", "168.1.10", false},
		{"http://192.168.1.10", "192.168.1.10", false},
	} {
		if err := (Config{Issuer: tc.issuer}).aboveIssuer(tc.domain); (err == nil) != tc.ok {
			t.Errorf("%q for %s: %v", tc.domain, tc.issuer, err)
		}
	}
	if _, err := load(t, testTOML(t, "look_domain = \"example.org\"\n", "")); err == nil || !strings.Contains(err.Error(), "look_domain") {
		t.Errorf("a domain that is not above the issuer loaded: %v", err)
	}
}

// The sections check themselves, and LoadConfig reports all of them at
// once, each named by its key in the file.
func TestLoadConfigReportsEverySection(t *testing.T) {
	doc := strings.NewReplacer(
		`issuer = "https://auth.example.test"`, `issuer = "auth.example.test"`,
		`security = "none"`, `security = "ssl"`,
		`url = "postgres://ward@127.0.0.1:1/ward"`, `url = "postgres://ward@127.0.0.1:1/ward"`+"\nmax_idle_conns = 50",
	).Replace(testTOML(t, "", `
[log]
format = "xml"

[telemetry]
trace_sample_ratio = 2
prometheus = true

[rate_limits.mail]
per_source = "often"

[rate_limits.login]
per_account = "0/1h"

[sms]
enabled = true
url = "http://texts.example.com/send"

[factors]
encryption_keys = "c2hvcnQ="

[redis]
url = "redis-password-in-a-url-without-a-scheme"

[internal]
disabled = true
`))
	_, err := load(t, doc)
	if err == nil {
		t.Fatal("an invalid configuration loaded")
	}
	for _, want := range []string{
		"conf: issuer (validate): must be a URL",
		"conf: database.max_idle_conns (validate): must not be more than max_open_conns (20)",
		"conf: smtp.security (validate): must be one of starttls, tls, none",
		"log.format: invalid",
		"conf: telemetry.trace_sample_ratio (validate): must be between 0 and 1",
		"rate_limits.mail.per_source: invalid",
		"conf: rate_limits.login.per_account (validate): rate must be positive",
		"conf: sms.url (validate): must be an https URL, or an http one on a private network",
		"conf: sms.secret (validate): is required",
		"conf: factors.encryption_keys (validate): must be 32 bytes in base64",
		"conf: redis.url (validate): must be a URL such as redis://",
		"conf: telemetry.prometheus (validate): needs the internal listener",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("no problem says %q:\n%v", want, err)
		}
	}
	if strings.Contains(err.Error(), "redis-password") {
		t.Errorf("a secret is in the report: %v", err)
	}
}

// Text messages go to a private endpoint or an https one, signed, once the
// endpoint is enabled.
func TestSMSEndpoint(t *testing.T) {
	cfg, err := load(t, testTOML(t, "", "\n[sms]\nenabled = true\nurl = \"http://sms.internal/send\"\nsecret = \"whsec_c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0\"\n"))
	if err != nil {
		t.Fatal(err)
	}
	if endpoint, err := cfg.SMS.endpoint(); err != nil || endpoint.URL != "http://sms.internal/send" || len(endpoint.Secrets) != 1 {
		t.Fatalf("got %v, %v", endpoint.URL, err)
	}
	if endpoint, err := (SMSConfig{}).endpoint(); err != nil || endpoint.URL != "" {
		t.Fatalf("without one: %v, %v", endpoint.URL, err)
	}
	_, err = load(t, testTOML(t, "", "\n[sms]\nenabled = true\nurl = \"https://api.example.com/sms\"\nsecret = \"nonsense!\"\n"))
	if err == nil || !strings.Contains(err.Error(), "conf: sms.secret (validate): must be whsec_") {
		t.Fatalf("a bad secret: %v", err)
	}
	_, err = load(t, testTOML(t, "", "\n[sms]\nenabled = true\nsecret = \"whsec_c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0\"\n"))
	if err == nil || !strings.Contains(err.Error(), "conf: sms.url (validate): is required") {
		t.Fatalf("enabled without a URL: %v", err)
	}
	_, err = load(t, testTOML(t, "", "\n[sms]\nenabled = true\nurl = \"https://api.example.com/sms\"\nsecret = \"whsec_c2hvcnQ=\"\n"))
	if err == nil || !strings.Contains(err.Error(), "conf: sms.secret (validate): must be whsec_") {
		t.Fatalf("a short secret: %v", err)
	}

	// Not enabled, a half-filled endpoint is neither checked nor posted to.
	cfg, err = load(t, testTOML(t, "", "\n[sms]\nurl = \"ftp://stale\"\nsecret = \"whsec_c2hvcnQ=\"\n"))
	if err != nil {
		t.Fatalf("a stale endpoint that is off stopped loading: %v", err)
	}
	if endpoint, err := cfg.SMS.endpoint(); err != nil || endpoint.URL != "" {
		t.Fatalf("off: %v, %v", endpoint.URL, err)
	}
}

// Authenticator secrets sealed by the secretbox ward had before seal/safe
// still open with the same key: safe reads the format secretbox wrote.
func TestFactorKeysOpenSecretsSealedBefore(t *testing.T) {
	keys, err := FactorConfig{EncryptionKeys: "BwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwcHBwc="}.keyring()
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := hex.DecodeString("4bb06f8ef8c216cba1c94a2b303493d598a3537907562737002ac266cab6f12f7e842df1feb14558f4d30af3ae36c80b")
	if err != nil {
		t.Fatal(err)
	}
	plain, err := keys.Open(sealed, []byte("0193c3b0-0000-7000-8000-000000000001"))
	if err != nil || string(plain) != "JBSWY3DPEHPK3PXP" {
		t.Fatalf("got %q, %v", plain, err)
	}
	if keys, err := (FactorConfig{EncryptionKeys: " "}).keyring(); keys != nil || err != nil {
		t.Fatalf("without a key: %v, %v", keys, err)
	}
}

// Service accounts are checked when loaded.
func TestConfigServices(t *testing.T) {
	good := strings.Repeat("ab", 32)
	cfg, err := load(t, testTOML(t, "", `
[services]
token_ttl = "10m"

[[services.accounts]]
name = "coffer"
secret_hash = "`+good+`"
audiences = ["ward"]
`))
	if err != nil || cfg.Services.TokenTTL != 10*time.Minute || len(cfg.Services.Accounts) != 1 || cfg.Services.Accounts[0].Audiences[0] != "ward" {
		t.Fatal(cfg.Services, err)
	}
	_, err = load(t, testTOML(t, "", `
[[services.accounts]]
name = "Coffer"
secret_hash = "plain"
`))
	for _, want := range []string{"services.accounts[0].name", "services.accounts[0].secret_hash", "services.accounts[0].audiences"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("no problem with %s: %v", want, err)
		}
	}
}

// The principal lookups are off until they are turned on, in the file or by
// variable. Who still sets coffer_origin, even to nothing, hears what took
// its place, wherever they set it, beside any other problem.
func TestConfigAuthz(t *testing.T) {
	if testConfig(t).Authz.Enabled {
		t.Fatal("on by default")
	}
	if cfg, err := load(t, testTOML(t, "", "\n[authz]\nenabled = true\n")); err != nil || !cfg.Authz.Enabled {
		t.Fatal(cfg.Authz, err)
	}
	file := writeFile(t, "good.toml", testTOML(t, "", ""))
	if cfg, err := LoadConfig([]string{"-config", file}, env(map[string]string{"WARD_AUTHZ_ENABLED": "true"})); err != nil || !cfg.Authz.Enabled {
		t.Fatal(cfg.Authz, err)
	}
	const told = "enabled = true under [authz] (WARD_AUTHZ_ENABLED)"
	for _, value := range []string{"", "disc:///coffer"} {
		_, err := load(t, testTOML(t, "coffer_origin = \""+value+"\"\n", ""))
		if err == nil || !strings.Contains(err.Error(), "line 1") || !strings.Contains(err.Error(), told) {
			t.Errorf("file, %q: %v", value, err)
		}
		_, err = LoadConfig([]string{"-config", file}, env(map[string]string{"WARD_COFFER_ORIGIN": value, "WARD_ADMIN_TOKEN": "short"}))
		if err == nil || !strings.Contains(err.Error(), "WARD_COFFER_ORIGIN: ") || !strings.Contains(err.Error(), told) || !strings.Contains(err.Error(), "admin_token") {
			t.Errorf("variable, %q: %v", value, err)
		}
	}
	for _, value := range []string{"", "disc:///coffer"} {
		consul := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = io.WriteString(w, testTOML(t, "coffer_origin = \""+value+"\"\n", ""))
		}))
		defer consul.Close()
		_, err := LoadConfig(nil, env(map[string]string{"WARD_CONSUL_KEY": "ward/config", "WARD_CONSUL_ADDR": consul.URL}))
		if err == nil || !strings.Contains(err.Error(), "ward/config") || !strings.Contains(err.Error(), told) {
			t.Errorf("Consul, %q: %v", value, err)
		}
	}
	if _, err := load(t, testTOML(t, "nonsense = 1\n", "")); err == nil || strings.Contains(err.Error(), "authz") {
		t.Errorf("another key: %v", err)
	}
}

func TestConsoleConfig(t *testing.T) {
	id := uuid.NewV7().String()
	cfg, err := load(t, testTOML(t, "", "\n[console]\napp = \""+id+"\"\n"))
	if err != nil || cfg.Console.App != id || !slices.Equal(cfg.Console.Roles, []string{"ward.admin"}) {
		t.Fatalf("got %+v, %v", cfg.Console, err)
	}
	if got, err := (ConsoleConfig{}).appID(); err != nil || got != app.ConsoleID {
		t.Fatalf("no app: %v, %v", got, err)
	}
	for settings, want := range map[string]string{
		`app = "console"`:                         "conf: console.app (validate): must be an app ID",
		`app = "` + id + `"` + "\nroles = []":     "conf: console.roles (validate): must have at least 1",
		`app = "` + id + `"` + "\nroles = [\"\"]": "conf: console.roles[0] (validate): is required",
	} {
		if _, err := load(t, testTOML(t, "", "\n[console]\n"+settings+"\n")); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", settings, err)
		}
	}
}

// Mail goes through the SMTP server unless mail.transport says bell, whose
// settings are checked only then.
func TestMailTransport(t *testing.T) {
	const url, secret = "url = \"http://127.0.0.1:9189/hooks/ward/mail\"\n", "secret = \"whsec_c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0\"\n"
	cfg, err := load(t, testTOML(t, "", "\n[mail.bell]\nurl = \"ftp://stale\"\n"))
	if err != nil || cfg.Mail.Transport != smtpTransport {
		t.Fatalf("by default: %q %v", cfg.Mail.Transport, err)
	}
	cfg, err = load(t, testTOML(t, "", "\n[mail]\ntransport = \"bell\"\n\n[mail.bell]\n"+url+secret))
	if err != nil {
		t.Fatal(err)
	}
	if endpoint, err := cfg.Mail.Bell.endpoint(); err != nil || endpoint.URL != "http://127.0.0.1:9189/hooks/ward/mail" || len(endpoint.Secrets) != 1 {
		t.Errorf("got %v, %v", endpoint.URL, err)
	}
	for tables, want := range map[string]string{
		"\n[mail]\ntransport = \"pigeon\"\n":                                                     "conf: mail.transport (validate): must be one of smtp, bell",
		"\n[mail]\ntransport = \"bell\"\n\n[mail.bell]\n" + secret:                               "conf: mail.bell.url (validate): is required",
		"\n[mail]\ntransport = \"bell\"\n\n[mail.bell]\nurl = \"http://example.com\"\n" + secret: "conf: mail.bell.url (validate): must be an https URL",
		"\n[mail]\ntransport = \"bell\"\n\n[mail.bell]\n" + url:                                  "conf: mail.bell.secret (validate): is required",
		"\n[mail]\ntransport = \"bell\"\n\n[mail.bell]\n" + url + "secret = \"nonsense!\"\n":     "conf: mail.bell.secret (validate): must be whsec_",
	} {
		if _, err := load(t, testTOML(t, "", tables)); err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "nonsense") {
			t.Errorf("%s: %v", want, err)
		}
	}
}

func TestBeaconTokensMustBeJSON(t *testing.T) {
	for tokens, ok := range map[string]bool{"": true, `{"a":"SECRET"}`: true, `{"a":"SECRET"`: false, `a=SECRET`: false} {
		_, err := load(t, testTOML(t, "beacon_tokens = '"+tokens+"'\n", ""))
		if ok != (err == nil) || !ok && (!strings.Contains(err.Error(), "must be a JSON object of app IDs") || strings.Contains(err.Error(), "SECRET")) {
			t.Errorf("%s: %v", tokens, err)
		}
	}
}
