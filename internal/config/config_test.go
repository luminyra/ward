package config

import (
	"encoding/base64"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/luminyra/conf"
	"github.com/luminyra/veto"
)

func TestEnvironment(t *testing.T) {
	key := base64.StdEncoding.EncodeToString(make([]byte, 32))
	t.Setenv("WARD_DATABASE_URL", "postgres://ward:database-placeholder@localhost/ward")
	t.Setenv("WARD_ISSUER", "https://issuer.example")
	t.Setenv("WARD_KEK", key)
	t.Setenv("WARD_KEK_PREVIOUS", key)
	t.Setenv("WARD_NATS_URL", "nats://ward:nats-placeholder@localhost")
	t.Setenv("WARD_BOOTSTRAP_PASSWORD", "bootstrap-placeholder")
	cfg, err := Load()
	if err != nil {
		t.Fatal("could not load valid configuration")
	}
	if cfg.HTTPAddr != ":8080" || cfg.GRPCAddr != ":9090" || cfg.SigningAlg != "EdDSA" ||
		!slices.Equal(cfg.Audience, []string{"api"}) || cfg.AccessTTL != 15*time.Minute ||
		cfg.SessionIdle != 336*time.Hour || cfg.SessionMax != 720*time.Hour ||
		cfg.LockoutThreshold != 5 || cfg.LockoutWindow != 15*time.Minute || cfg.LockoutDuration != 15*time.Minute ||
		cfg.AuthRate != 50 || cfg.AuthBurst != 100 || cfg.AuditRetention != 8760*time.Hour {
		t.Fatal("configuration defaults do not match the ward profile")
	}
	rendered := conf.Redact(cfg).String()
	for _, private := range []string{"database-placeholder", "nats-placeholder", "bootstrap-placeholder", key} {
		if strings.Contains(rendered, private) {
			t.Fatal("redacted configuration exposed a credential")
		}
	}
	t.Setenv("WARD_AUDIENCE", "api,internal")
	t.Setenv("WARD_SIGNING_ALG", "ES256")
	t.Setenv("WARD_ISSUER", "http://127.0.0.1:8080")
	cfg, err = Load()
	if err != nil || !slices.Equal(cfg.Audience, []string{"api", "internal"}) || cfg.SigningAlg != "ES256" {
		t.Fatal("configuration did not apply environment overrides")
	}
}

func TestValidation(t *testing.T) {
	cfg := Config{
		DatabaseURL: "postgres://localhost/ward", NATSURL: "nats://localhost", Issuer: "http://[::1]:8080",
		Audience: []string{"api"}, KEK: base64.StdEncoding.EncodeToString(make([]byte, 32)),
		HTTPAddr: ":8080", GRPCAddr: ":9090", SigningAlg: "EdDSA", AccessTTL: time.Minute,
		SessionIdle: time.Hour, SessionMax: 2 * time.Hour, LockoutThreshold: 5, LockoutWindow: time.Minute,
		LockoutDuration: time.Minute, AuthRate: 1, AuthBurst: 1, AuditRetention: time.Hour,
	}
	if err := cfg.Validate(); err != nil {
		t.Fatal("IPv6 loopback test profile was rejected")
	}
	tables := []struct {
		field string
		edit  func(*Config)
	}{
		{"DatabaseURL", func(c *Config) { c.DatabaseURL = "" }},
		{"Issuer", func(c *Config) { c.Issuer = "http://issuer.example" }},
		{"Issuer", func(c *Config) { c.Issuer = "https://" }},
		{"Audience", func(c *Config) { c.Audience = nil }},
		{"Audience[1]", func(c *Config) { c.Audience = []string{"api", ""} }},
		{"KEK", func(c *Config) { c.KEK = "malformed-test-value" }},
		{"KEKPrevious", func(c *Config) { c.KEKPrevious = "a2V5" }},
		{"NATSURL", func(c *Config) { c.NATSURL = "" }},
		{"SigningAlg", func(c *Config) { c.SigningAlg = "HS256" }},
		{"AccessTTL", func(c *Config) { c.AccessTTL = time.Second }},
		{"AccessTTL", func(c *Config) { c.AccessTTL = time.Hour + time.Second }},
		{"SessionIdle", func(c *Config) { c.SessionIdle = 3 * time.Hour }},
		{"SessionMax", func(c *Config) { c.SessionMax = -time.Hour }},
		{"LockoutThreshold", func(c *Config) { c.LockoutThreshold = 0 }},
		{"LockoutWindow", func(c *Config) { c.LockoutWindow = 0 }},
		{"LockoutDuration", func(c *Config) { c.LockoutDuration = 0 }},
		{"AuthRate", func(c *Config) { c.AuthRate = math.Inf(1) }},
		{"AuthRate", func(c *Config) { c.AuthRate = math.NaN() }},
		{"AuthBurst", func(c *Config) { c.AuthBurst = 0 }},
		{"AuditRetention", func(c *Config) { c.AuditRetention = 0 }},
	}
	for _, tc := range tables {
		t.Run(tc.field, func(t *testing.T) {
			c := cfg
			tc.edit(&c)
			err := c.Validate()
			if err != nil && strings.Contains(err.Error(), "malformed-test-value") {
				t.Fatal("validation error exposed a credential")
			}
			invalid, ok := errors.AsType[*veto.Error](err)
			if !ok || !slices.ContainsFunc(invalid.Violations, func(v veto.Violation) bool {
				return v.Field == tc.field
			}) {
				t.Fatalf("expected a violation for %s", tc.field)
			}
		})
	}
}
