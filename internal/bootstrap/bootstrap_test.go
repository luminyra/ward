package bootstrap

import (
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/luminyra/ioc"
	"github.com/luminyra/ward/internal/port/rpc"
)

func testConfig(t *testing.T) Config {
	return Config{
		DatabaseURL: "postgres://ward@127.0.0.1:1/ward", Issuer: "https://auth.example.test", SigningKeys: testKey(t),
		AccessTokenTTL: 15 * time.Minute, RefreshTokenTTL: time.Hour, SessionTTL: 2 * time.Hour,
		SMTPAddr: "127.0.0.1:1", SMTPSecurity: "none", SMTPFrom: "no-reply@example.test",
		GRPCAddr: "127.0.0.1:0", HTTPAddr: "127.0.0.1:0",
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
	if err := c.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
}

// Bad signing keys and mail settings surface when the service is built.
func TestRegisterReportsBadSettings(t *testing.T) {
	for name, edit := range map[string]func(*Config){
		"signing keys": func(c *Config) { c.SigningKeys = "nope" },
		"issuer":       func(c *Config) { c.Issuer = "" },
		"SMTP":         func(c *Config) { c.SMTPAddr = "no-port" },
	} {
		cfg := testConfig(t)
		edit(&cfg)
		c := ioc.New()
		Register(c, cfg, slog.New(slog.DiscardHandler))
		if _, err := c.Resolve[*Service](); err == nil {
			t.Errorf("%s: the service was built", name)
		}
		c.Close(t.Context())
	}
}

// A provider stops at its first missing dependency and reports it.
func TestMissingPartsAreReported(t *testing.T) {
	c := ioc.New()
	registerServer(c)
	if _, err := c.Resolve[*rpc.Auth](); !errors.Is(err, ioc.ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}
