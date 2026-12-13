package ward

import (
	"bytes"
	"errors"
	"log/slog"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/ioc"
	"github.com/luminyra/memo"
	"github.com/luminyra/sl"
	"github.com/luminyra/ward/internal/adapter/appcache"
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
