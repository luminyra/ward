package ward

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/ioc"
	"github.com/luminyra/memo"
	"github.com/luminyra/sl"
	"github.com/luminyra/ward/internal/adapter/appcache"
	"github.com/luminyra/ward/internal/adapter/webhook"
	natsgo "github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

// Every secret setting is masked wherever it is logged, by its name.
func TestNewLoggerMasksSecrets(t *testing.T) {
	var out bytes.Buffer
	logger := NewLogger(sl.Config{}, &out)
	logger.Info("x", "admin_token", "admin-value", slog.Group("smtp", "password", "smtp-value"), "signing_keys", "pem-value", "issuer", "https://auth.example.com")
	for _, secret := range []string{"admin-value", "smtp-value", "pem-value"} {
		if strings.Contains(out.String(), secret) {
			t.Errorf("%s was logged: %s", secret, out.String())
		}
	}
	if !strings.Contains(out.String(), "https://auth.example.com") {
		t.Fatalf("a setting that is not secret was masked: %s", out.String())
	}
}

// The request log masks the OpenID hints that name a user, and leaves the
// package-wide sl.SecretKeys alone.
func TestRequestLogMasksHints(t *testing.T) {
	before := slices.Clone(sl.SecretKeys)
	var out bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&out, nil))
	handler := sl.HTTPMiddleware(logger, requestLog(Config{AccessLog: true}))(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	handler.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/oauth2/authorize?login_hint=ada&id_token_hint=jwt&state=s", nil))
	if strings.Contains(out.String(), "ada") || strings.Contains(out.String(), "jwt") || !strings.Contains(out.String(), "state=s") {
		t.Fatalf("logged: %s", out.String())
	}
	if !slices.Equal(sl.SecretKeys, before) {
		t.Fatalf("sl.SecretKeys changed: %v", sl.SecretKeys)
	}
}

// The pool connects lazily, so the whole service assembles without a
// database.
func TestRegisterAssemblesTheService(t *testing.T) {
	c := ioc.New()
	Register(c, testConfig(t), slog.New(slog.DiscardHandler))
	if _, err := c.Resolve[*Service](); err != nil {
		t.Fatal(err)
	}
	cache := c.Need[*appcache.ReadModel]()
	if err := c.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Closing the container closes the auth cache, which then looks up
	// nothing more.
	if _, err := cache.AppByID(t.Context(), uuid.NewV7()); !errors.Is(err, memo.ErrClosed) {
		t.Fatalf("got %v, want memo.ErrClosed", err)
	}
}

// Bad signing keys and mail settings surface when the service is built.
func TestRegisterReportsBadSettings(t *testing.T) {
	for name, edit := range map[string]func(*Config){
		"signing keys": func(c *Config) { c.Tokens.SigningKeys = "nope" },
		"issuer":       func(c *Config) { c.Issuer = "" },
		"SMTP":         func(c *Config) { c.SMTP.Addr = "no-port" },
		"rate limit":   func(c *Config) { c.RateLimits.MaxKeys = 0 },
	} {
		cfg := testConfig(t)
		edit(&cfg)
		c := ioc.New()
		Register(c, cfg, slog.New(slog.DiscardHandler))
		if _, err := c.Resolve[*Service](); err == nil {
			t.Errorf("%s: the service was built", name)
		}
		if err := c.Close(t.Context()); err != nil {
			t.Errorf("%s: close: %v", name, err)
		}
	}
}

// A provider stops at its first missing dependency and reports it.
func TestMissingPartsAreReported(t *testing.T) {
	c := ioc.New()
	registerService(c)
	if _, err := c.Resolve[*Service](); !errors.Is(err, ioc.ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}

// Mail holds links with live tokens, so the relay keeps none of it: sent
// rows go as they are marked, and dead letters leave the table too.
func TestRelayKeepsNoMail(t *testing.T) {
	cfg := relayConfig(slog.New(slog.DiscardHandler))
	if cfg.Retention >= 0 {
		t.Errorf("Retention %v keeps sent mail", cfg.Retention)
	}
	if cfg.DeadLetter == nil {
		t.Error("dead letters stay in the outbox table")
	}
}

// With nats.url, the service is built with the relay of the events, even
// before NATS answers; a bad operator's webhook stops it.
func TestRegisterWithNATSAndWebhooks(t *testing.T) {
	cfg := testConfig(t)
	cfg.NATS.URL = "nats://127.0.0.1:1"
	cfg.Webhooks = []WebhookConfig{{Name: "audit", URL: "https://audit.example.com", Secrets: []string{testSecret}, Enabled: true}}
	c := ioc.New()
	Register(c, cfg, slog.New(slog.DiscardHandler))
	if _, err := c.Resolve[*Service](); err != nil {
		t.Fatal(err)
	}
	if err := c.Close(t.Context()); err != nil {
		t.Fatal(err)
	}

	cfg.Webhooks[0].Secrets = []string{"nope"}
	c = ioc.New()
	Register(c, cfg, slog.New(slog.DiscardHandler))
	if _, err := c.Resolve[*Service](); err == nil {
		t.Fatal("a bad webhook secret was taken")
	}
	if err := c.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
}

const testSecret = "whsec_c2VjcmV0c2VjcmV0c2VjcmV0c2VjcmV0"

// A reload applies the operator's webhooks and admin token at once.
func TestServiceAppliesReloads(t *testing.T) {
	path := writeFile(t, "ward.toml", testTOML(t, "", ""))
	live, err := WatchConfig([]string{"-config", path}, noEnv)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	c := ioc.New()
	Register(c, *live.Get(), slog.New(slog.NewTextHandler(&logs, nil)))
	t.Cleanup(func() { _ = c.Close(context.Background()) })
	service, err := c.Resolve[*Service]()
	if err != nil {
		t.Fatal(err)
	}
	service.Watch(live)
	hooks := c.Need[*webhook.Webhooks]()
	if _, err := hooks.Resolve(t.Context(), "config:audit"); err == nil {
		t.Fatal("a webhook before it was configured")
	}

	doc := testTOML(t, "admin_token = \""+strings.Repeat("c", 40)+"\"\n", "\n[[webhooks]]\nname = \"audit\"\nurl = \"https://audit.example.com/ward\"\nsecrets = [\""+testSecret+"\"]\nenabled = true\n")
	if err := os.WriteFile(path, []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := live.Reload(); err != nil {
		t.Fatal(err)
	}
	if endpoint, err := hooks.Resolve(t.Context(), "config:audit"); err != nil || endpoint.URL != "https://audit.example.com/ward" {
		t.Fatalf("got %v, %v", endpoint.URL, err)
	}
	if err := service.Apply(Config{Webhooks: []WebhookConfig{{Apps: []string{"shop"}, Enabled: true}}}); err == nil {
		t.Fatal("a bad webhook was applied")
	}

	// A change that waits for a restart, and one that does not load, are
	// logged.
	if err := os.WriteFile(path, []byte(strings.Replace(doc, "https://auth.example.test", "https://moved.example.test", 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = live.Reload()
	if err := os.WriteFile(path, []byte(doc+"admin_token: short\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	_ = live.Reload()
	for _, want := range []string{"configuration reloaded", "takes effect after a restart", "configuration not reloaded"} {
		if !strings.Contains(logs.String(), want) {
			t.Errorf("no %q in the log:\n%s", want, logs.String())
		}
	}
}

// The stream is made sure of before the first message, again after a
// failure, and after that only once a publication finds no stream.
func TestStreamPublisher(t *testing.T) {
	var ensured, published int
	fail := errors.New("no NATS")
	var refusal error
	next := publishFunc(func() error { published++; return refusal })
	p := &streamPublisher{next: next, ensure: func(context.Context) error {
		ensured++
		if ensured == 1 {
			return fail
		}
		return nil
	}}
	if err := p.Publish(t.Context(), dove.Message{}); !errors.Is(err, fail) || published != 0 {
		t.Fatalf("got %v, %d published", err, published)
	}
	for range 2 {
		if err := p.Publish(t.Context(), dove.Message{}); err != nil {
			t.Fatal(err)
		}
	}
	if ensured != 2 || published != 2 || p.System() != "nats" {
		t.Fatalf("ensured %d times, published %d", ensured, published)
	}
	for _, c := range []struct {
		err     error
		ensures int
	}{
		{context.DeadlineExceeded, 0}, {natsgo.ErrConnectionClosed, 0}, {natsgo.ErrTimeout, 0},
		{jetstream.ErrNoStreamResponse, 1}, {natsgo.ErrNoResponders, 1},
	} {
		before := ensured
		refusal = fmt.Errorf("publish: %w", c.err)
		if err := p.Publish(t.Context(), dove.Message{}); !errors.Is(err, c.err) {
			t.Fatalf("got %v, want %v", err, c.err)
		}
		refusal = nil
		if err := p.Publish(t.Context(), dove.Message{}); err != nil || ensured != before+c.ensures {
			t.Errorf("after %v: ensured %d times, want %d: %v", c.err, ensured-before, c.ensures, err)
		}
	}
}

// publishFunc is a publisher that calls itself for each publication.
type publishFunc func() error

func (f publishFunc) Publish(context.Context, ...dove.Message) error { return f() }
