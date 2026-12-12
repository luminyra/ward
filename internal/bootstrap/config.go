package bootstrap

import (
	"net/mail"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/luminyra/conf"
	"github.com/luminyra/veto"
	mailer "github.com/luminyra/ward/internal/adapter/mail"
)

// Config comes from WARD_ environment variables. Each secret may instead
// come from a file named by the variable with a _FILE suffix, such as
// WARD_SIGNING_KEYS_FILE.
//
//	WARD_DATABASE_URL       PostgreSQL connection URL (required, secret)
//	WARD_ADMIN_TOKEN        operator bearer token for the admin API, at
//	                        least 32 characters; empty disables the admin
//	                        API (secret)
//	WARD_ISSUER             ward's public URL, such as
//	                        https://auth.example.com: the iss of access
//	                        tokens, whose keys are at
//	                        <issuer>/.well-known/jwks.json (required)
//	WARD_SIGNING_KEYS       PEM PKCS #8 private keys; the first signs
//	                        access tokens (required, secret)
//	WARD_ACCESS_TOKEN_TTL   access token lifetime, default 15m
//	WARD_REFRESH_TOKEN_TTL  how long an unused session stays signed in,
//	                        default 720h (30 days)
//	WARD_SESSION_TTL        longest session lifetime, default 2160h (90 days)
//	WARD_SMTP_ADDR          mail server host:port (required)
//	WARD_SMTP_SECURITY      starttls (default), tls, or none
//	WARD_SMTP_USERNAME      SMTP login; empty sends without one
//	WARD_SMTP_PASSWORD      SMTP password (secret)
//	WARD_SMTP_FROM          sender, such as "Ward <no-reply@example.com>"
//	                        (required)
//	WARD_TRUSTED_PROXIES    comma-separated CIDRs of reverse proxies whose
//	                        X-Forwarded-For is believed
//	WARD_GRPC_ADDR          gRPC listen address, default :9090
//	WARD_HTTP_ADDR          HTTP listen address, default :8080
type Config struct {
	DatabaseURL     string        `env:"DATABASE_URL" secret:"true"`
	AdminToken      string        `env:"ADMIN_TOKEN" secret:"true"`
	Issuer          string        `env:"ISSUER"`
	SigningKeys     string        `env:"SIGNING_KEYS" secret:"true"`
	AccessTokenTTL  time.Duration `env:"ACCESS_TOKEN_TTL" default:"15m"`
	RefreshTokenTTL time.Duration `env:"REFRESH_TOKEN_TTL" default:"720h"`
	SessionTTL      time.Duration `env:"SESSION_TTL" default:"2160h"`
	SMTPAddr        string        `env:"SMTP_ADDR"`
	SMTPSecurity    string        `env:"SMTP_SECURITY" default:"starttls"`
	SMTPUsername    string        `env:"SMTP_USERNAME"`
	SMTPPassword    string        `env:"SMTP_PASSWORD" secret:"true"`
	SMTPFrom        string        `env:"SMTP_FROM"`
	TrustedProxies  []string      `env:"TRUSTED_PROXIES"`
	GRPCAddr        string        `env:"GRPC_ADDR" default:":9090"`
	HTTPAddr        string        `env:"HTTP_ADDR" default:":8080"`
}

// LoadConfig reads and validates the environment.
func LoadConfig() (Config, error) {
	cfg, err := conf.Load[Config](conf.Env("WARD"))
	if err != nil {
		return cfg, err
	}
	return cfg, cfg.Validate()
}

// Validate reports every invalid setting at once.
func (cfg Config) Validate() error {
	positive := veto.Min(time.Second)
	return veto.All(
		veto.Field("WARD_DATABASE_URL", cfg.DatabaseURL, veto.Required[string]),
		veto.Field("WARD_ADMIN_TOKEN", cfg.AdminToken, adminToken),
		veto.Field("WARD_ISSUER", cfg.Issuer, veto.Required[string], issuer),
		veto.Field("WARD_SIGNING_KEYS", cfg.SigningKeys, veto.Required[string]),
		veto.Field("WARD_ACCESS_TOKEN_TTL", cfg.AccessTokenTTL, positive, veto.Max(24*time.Hour)),
		veto.Field("WARD_REFRESH_TOKEN_TTL", cfg.RefreshTokenTTL, positive),
		veto.Field("WARD_SESSION_TTL", cfg.SessionTTL, veto.Min(cfg.RefreshTokenTTL)),
		veto.Field("WARD_SMTP_ADDR", cfg.SMTPAddr, veto.Required[string]),
		veto.Field("WARD_SMTP_SECURITY", mailer.Security(cfg.SMTPSecurity),
			veto.OneOf(mailer.StartTLS, mailer.ImplicitTLS, mailer.Plaintext)),
		veto.Field("WARD_SMTP_FROM", cfg.SMTPFrom, veto.Required[string], address),
		veto.Each("WARD_TRUSTED_PROXIES", cfg.TrustedProxies, prefix),
	)
}

// adminToken accepts an empty token, which disables the admin API, or a
// long one that cannot be mistaken for an app's secret key.
func adminToken(token string) error {
	if token == "" {
		return nil
	}
	if strings.HasPrefix(token, "sk_") {
		return veto.Fail("RESERVED_PREFIX", "must not start with sk_")
	}
	return veto.MinRunes(32)(token)
}

// issuer accepts an absolute http(s) URL without a query or fragment.
func issuer(s string) error {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return veto.Fail("INVALID_ISSUER", "must be a URL such as https://auth.example.com")
	}
	return nil
}

func address(s string) error {
	if _, err := mail.ParseAddress(s); err != nil {
		return veto.Fail("INVALID_ADDRESS", "must be an address such as Ward <no-reply@example.com>")
	}
	return nil
}

func prefix(s string) error {
	if _, err := netip.ParsePrefix(strings.TrimSpace(s)); err != nil {
		return veto.Fail("INVALID_CIDR", "must be a CIDR such as 10.0.0.0/8")
	}
	return nil
}

// trustedProxies parses the validated WARD_TRUSTED_PROXIES.
func (cfg Config) trustedProxies() []netip.Prefix {
	out := make([]netip.Prefix, 0, len(cfg.TrustedProxies))
	for _, s := range cfg.TrustedProxies {
		if p, err := netip.ParsePrefix(strings.TrimSpace(s)); err == nil {
			out = append(out, p.Masked())
		}
	}
	return out
}
