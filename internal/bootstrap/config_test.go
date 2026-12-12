package bootstrap

import (
	"crypto/ed25519"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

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

func setRequired(t *testing.T) {
	t.Setenv("WARD_DATABASE_URL", "postgres://localhost/ward")
	t.Setenv("WARD_ISSUER", "https://auth.example.test")
	t.Setenv("WARD_SIGNING_KEYS", testKey(t))
	t.Setenv("WARD_SMTP_ADDR", "mail.example.test:587")
	t.Setenv("WARD_SMTP_FROM", "Ward <no-reply@example.test>")
}

func TestLoadConfig(t *testing.T) {
	setRequired(t)
	cfg, err := LoadConfig()
	if err != nil {
		t.Fatal(err)
	}
	if cfg.GRPCAddr != ":9090" || cfg.HTTPAddr != ":8080" || cfg.AdminToken != "" || cfg.AccessTokenTTL != 15*time.Minute ||
		cfg.RefreshTokenTTL != 30*24*time.Hour || cfg.SessionTTL != 90*24*time.Hour || cfg.SMTPSecurity != "starttls" {
		t.Fatalf("defaults: %+v", cfg)
	}
	t.Setenv("WARD_TRUSTED_PROXIES", "10.0.0.0/8, 192.168.1.7/32")
	t.Setenv("WARD_ADMIN_TOKEN", strings.Repeat("x", 32))
	if cfg, err = LoadConfig(); err != nil || cfg.AdminToken == "" || len(cfg.trustedProxies()) != 2 {
		t.Fatalf("got %+v, %v", cfg, err)
	}
	t.Setenv("WARD_ACCESS_TOKEN_TTL", "soon")
	if _, err := LoadConfig(); err == nil {
		t.Fatal("an unparsable duration was accepted")
	}
}

func TestConfigReportsEveryProblem(t *testing.T) {
	cfg := Config{
		AdminToken: "sk_" + strings.Repeat("x", 40), Issuer: "auth.example.test", AccessTokenTTL: 48 * time.Hour,
		RefreshTokenTTL: time.Hour, SessionTTL: time.Minute, SMTPSecurity: "ssl", SMTPFrom: "nope",
		TrustedProxies: []string{"10.0.0.0/8", "nope"},
	}
	var ve *veto.Error
	if !errors.As(cfg.Validate(), &ve) {
		t.Fatal("an invalid configuration passed")
	}
	var fields []string
	for _, v := range ve.Violations {
		fields = append(fields, v.Field)
	}
	for _, want := range []string{
		"WARD_DATABASE_URL", "WARD_ADMIN_TOKEN", "WARD_ISSUER", "WARD_SIGNING_KEYS", "WARD_ACCESS_TOKEN_TTL",
		"WARD_SESSION_TTL", "WARD_SMTP_ADDR", "WARD_SMTP_SECURITY", "WARD_SMTP_FROM", "WARD_TRUSTED_PROXIES[1]",
	} {
		if !slices.Contains(fields, want) {
			t.Errorf("no violation for %s in %v", want, fields)
		}
	}
	if err := adminToken("too-short"); err == nil {
		t.Fatal("a short admin token was accepted")
	}
}
