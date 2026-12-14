package ward

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/resil"
	"github.com/luminyra/sl"
	"github.com/luminyra/veto"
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

// testYAML returns a configuration file with every required setting, and
// listeners that pick free ports.
func testYAML(t *testing.T) string {
	t.Helper()
	return fmt.Sprintf(`
issuer: https://auth.example.test
database:
  url: postgres://ward@127.0.0.1:1/ward
http:
  addr: 127.0.0.1:0
grpc:
  addr: 127.0.0.1:0
tokens:
  signing_keys: |
%s
smtp:
  addr: 127.0.0.1:1
  security: none
  from: no-reply@example.test
`, indent(testKey(t)))
}

// indent indents a PEM block for a YAML block scalar under tokens.
func indent(pem string) string {
	return "    " + strings.ReplaceAll(strings.TrimSpace(pem), "\n", "\n    ")
}

// load loads the configuration file doc.
func load(t *testing.T, doc string) (Config, error) {
	t.Helper()
	return LoadConfig([]string{"-config", writeFile(t, "ward.yaml", doc)})
}

// testConfig returns the defaults with every required setting filled in.
func testConfig(t *testing.T) Config {
	t.Helper()
	cfg, err := load(t, testYAML(t))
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
	doc := strings.Replace(testYAML(t), "http:\n  addr: 127.0.0.1:0\n", `http:
  addr: ":8081"
  trusted_proxies: [10.0.0.0/8, 192.168.1.7/32]
`, 1)
	cfg, err := load(t, doc+`
admin_token: `+strings.Repeat("x", 32)+`
rate_limits:
  mail:
    per_source: 2/1h burst=2
log:
  level: debug
  format: text
telemetry:
  otlp_endpoint: collector:4317
  trace_sample_ratio: 0.25
redis:
  url: rediss://:secret@redis.internal:6380/1
internal:
  disabled: true
access_log: false
`)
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
		"misspelled key":    "smtp:\n  adress: x\n", //nolint:misspell // the misspelling is the test
		"bad duration":      "tokens:\n  access_ttl: soon\n",
		"bad rate limit":    "rate_limits:\n  login:\n    per_account: often\n",
		"one login limit":   "rate_limits:\n  login: 10/1h burst=10\n",
		"bad log level":     "log:\n  level: loud\n",
		"bad trusted proxy": "http:\n  trusted_proxies: [nope]\n",
		"missing every key": "",
	} {
		if _, err := load(t, strings.ReplaceAll(doc, `\n`, "\n")); err == nil {
			t.Errorf("%s: the file was accepted", name)
		}
	}
	if _, err := LoadConfig([]string{"-config", filepath.Join(t.TempDir(), "missing.yaml")}); err == nil {
		t.Error("a missing file was accepted")
	}
	if _, err := LoadConfig([]string{"-h"}); !errors.Is(err, flag.ErrHelp) {
		t.Errorf("-h: %v", err)
	}
}

// The file is the only source, secrets included: the environment neither
// names it, fills it in, nor overrides it.
func TestLoadConfigIgnoresTheEnvironment(t *testing.T) {
	doc := strings.Replace(testYAML(t), "  security: none", "  security: none\n  username: ${WARD_TEST_USER}", 1)
	path := writeFile(t, "ward.yaml", strings.Replace(doc, "issuer: https://auth.example.test", "issuer: https://file.example.test", 1))
	t.Setenv("WARD_TEST_USER", "ward")
	t.Setenv("WARD_CONFIG", path)
	t.Setenv("WARD_ISSUER", "https://env.example.test")
	t.Setenv("WARD_HTTP_ADDR", ":1")
	cfg, err := LoadConfig([]string{"-config", path})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Issuer != "https://file.example.test" || cfg.HTTP.Addr != "127.0.0.1:0" || cfg.SMTP.Username != "${WARD_TEST_USER}" {
		t.Fatalf("the environment reached the configuration: %+v", cfg)
	}
	if _, err := LoadConfig(nil); err == nil || !strings.Contains(err.Error(), "issuer (required)") {
		t.Fatalf("WARD_CONFIG named the file: %v", err)
	}
}

// The shipped example, its secrets filled in as deploy/dev.sh fills them,
// loads, and matches the defaults it documents, but for counting in the Redis
// that Compose runs.
func TestShippedConfigLoads(t *testing.T) {
	shipped, err := os.ReadFile("../../deploy/ward.yaml")
	if err != nil {
		t.Fatal(err)
	}
	doc := strings.Replace(string(shipped), "  signing_keys: \"\"", "  signing_keys: |\n"+indent(testKey(t)), 1)
	cfg, err := load(t, doc)
	if err != nil {
		t.Fatal(err)
	}
	defaults := testConfig(t)
	if cfg.Tokens.AccessTTL != defaults.Tokens.AccessTTL || cfg.Tokens.RefreshReuseGrace != defaults.Tokens.RefreshReuseGrace || cfg.RateLimits != defaults.RateLimits || cfg.AuthCache != defaults.AuthCache ||
		cfg.Database != (cask.PoolConfig{URL: cfg.Database.URL, MaxOpenConns: 20, MaxIdleConns: 10, ConnMaxLifetime: 30 * time.Minute}) ||
		cfg.SMTP.Timeout != defaults.SMTP.Timeout || !reflect.DeepEqual(cfg.Telemetry, defaults.Telemetry) || cfg.Log != defaults.Log ||
		cfg.Redis.URL != "redis://redis:6379/0" || cfg.Internal != defaults.Internal || cfg.AccessLog != defaults.AccessLog {
		t.Fatalf("deploy/ward.yaml differs from the defaults: %+v", cfg)
	}
}

// Config checks what cuts across sections; every problem is reported.
func TestConfigReportsEveryProblem(t *testing.T) {
	cfg := Config{
		AdminToken: "sk_" + strings.Repeat("x", 40), Issuer: "auth.example.test",
		Tokens:    TokenConfig{AccessTTL: 48 * time.Hour, RefreshTTL: time.Hour, SessionTTL: time.Minute, RefreshReuseGrace: 2 * time.Minute},
		AuthCache: AuthCacheConfig{TTL: 10 * time.Minute, SecretKeyTTL: 11 * time.Minute},
		Passwords: PasswordConfig{BreachCheckURL: "api.pwnedpasswords.com/range"},
	}
	var ve *veto.Error
	if !errors.As(cfg.Validate(), &ve) {
		t.Fatal("an invalid configuration passed")
	}
	var fields []string
	for _, v := range ve.Violations {
		fields = append(fields, v.Field)
	}
	for _, want := range []string{"issuer", "admin_token", "tokens.access_ttl", "tokens.session_ttl", "tokens.refresh_reuse_grace", "rate_limits.max_keys",
		"auth_cache.ttl", "auth_cache.secret_key_ttl", "auth_cache.capacity", "passwords.breach_check_url"} {
		if !slices.Contains(fields, want) {
			t.Errorf("no violation for %s in %v", want, fields)
		}
	}
	if err := adminToken("too-short"); err == nil {
		t.Fatal("a short admin token was accepted")
	}
}

// The sections check themselves, and LoadConfig reports all of them at
// once, each named by its key in the file.
func TestLoadConfigReportsEverySection(t *testing.T) {
	doc := strings.NewReplacer(
		"issuer: https://auth.example.test", "issuer: auth.example.test",
		"  security: none", "  security: ssl",
	).Replace(testYAML(t)) + `
log:
  format: xml
telemetry:
  trace_sample_ratio: 2
  prometheus: true
rate_limits:
  mail:
    per_source: often
  login:
    per_account: 0/1h
sms:
  url: http://texts.example.com/send
factors:
  encryption_keys: c2hvcnQ=
redis:
  url: redis-password-in-a-url-without-a-scheme
internal:
  disabled: true
`
	doc = strings.Replace(doc, "  url: postgres://ward@127.0.0.1:1/ward", "  url: postgres://ward@127.0.0.1:1/ward\n  max_idle_conns: 50", 1)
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

// Text messages go to a private endpoint or an https one, signed.
func TestSMSEndpoint(t *testing.T) {
	cfg, err := load(t, testYAML(t)+"sms:\n  url: http://sms.internal/send\n  secret: whsec_c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0\n")
	if err != nil {
		t.Fatal(err)
	}
	if endpoint, err := cfg.SMS.endpoint(); err != nil || endpoint.URL != "http://sms.internal/send" || len(endpoint.Secrets) != 1 {
		t.Fatalf("got %v, %v", endpoint.URL, err)
	}
	if endpoint, err := (SMSConfig{}).endpoint(); err != nil || endpoint.URL != "" {
		t.Fatalf("without one: %v, %v", endpoint.URL, err)
	}
	_, err = load(t, testYAML(t)+"sms:\n  url: https://api.example.com/sms\n  secret: nonsense!\n")
	if err == nil || !strings.Contains(err.Error(), "conf: sms.secret (validate): must be whsec_") {
		t.Fatalf("a bad secret: %v", err)
	}
}
