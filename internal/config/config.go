// Package config loads and validates the ward process configuration.
package config

import (
	"encoding/base64"
	"math"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/luminyra/conf"
	"github.com/luminyra/veto"
)

// Config defines how ward serves requests and connects to its dependencies.
type Config struct {
	DatabaseURL        string        `env:"DATABASE_URL" secret:"true"`
	Issuer             string        `env:"ISSUER"`
	Audience           []string      `env:"AUDIENCE" default:"api"`
	FirstPartyClientID string        `env:"FIRST_PARTY_CLIENT_ID" default:"ward"`
	KEK                string        `env:"KEK" secret:"true"`
	KEKPrevious        string        `env:"KEK_PREVIOUS" secret:"true"`
	HTTPAddr           string        `env:"HTTP_ADDR" default:":8080"`
	GRPCAddr           string        `env:"GRPC_ADDR" default:":9090"`
	NATSURL            string        `env:"NATS_URL" secret:"true"`
	ConsulAddr         string        `env:"CONSUL_ADDR"`
	SigningAlg         string        `env:"SIGNING_ALG" default:"EdDSA"`
	AccessTTL          time.Duration `env:"ACCESS_TTL" default:"15m"`
	SessionIdle        time.Duration `env:"SESSION_IDLE" default:"336h"`
	SessionMax         time.Duration `env:"SESSION_MAX" default:"720h"`
	LockoutThreshold   int           `env:"LOCKOUT_THRESHOLD" default:"5"`
	LockoutWindow      time.Duration `env:"LOCKOUT_WINDOW" default:"15m"`
	LockoutDuration    time.Duration `env:"LOCKOUT_DURATION" default:"15m"`
	AuthRate           float64       `env:"AUTH_RATE" default:"50"`
	AuthBurst          int           `env:"AUTH_BURST" default:"100"`
	AuditRetention     time.Duration `env:"AUDIT_RETENTION" default:"8760h"`
	BootstrapEmail     string        `env:"BOOTSTRAP_EMAIL"`
	BootstrapPassword  string        `env:"BOOTSTRAP_PASSWORD" secret:"true"`
}

// Load reads the WARD_ environment and applies the configuration defaults.
func Load() (Config, error) {
	return conf.Load[Config](conf.Env("WARD"))
}

var (
	signingAlgorithms = veto.OneOf("EdDSA", "ES256")
	accessLifetime    = veto.Between(time.Minute, time.Hour)
	positiveDuration  = veto.Min(time.Nanosecond)
	positiveCount     = veto.Min(1)
)

// Validate checks the required values, lifetimes, and rate limits.
func (c Config) Validate() error {
	return veto.All(
		veto.Field("DatabaseURL", c.DatabaseURL, veto.Required),
		veto.Field("Issuer", c.Issuer, veto.Required, veto.URL, issuerTransport),
		veto.Field("Audience", c.Audience, veto.NotEmpty),
		veto.Each("Audience", c.Audience, veto.Required),
		veto.Field("KEK", c.KEK, veto.Required, keyEncoding),
		veto.When(c.KEKPrevious != "", veto.Field("KEKPrevious", c.KEKPrevious, keyEncoding)),
		veto.Field("HTTPAddr", c.HTTPAddr, veto.Required),
		veto.Field("GRPCAddr", c.GRPCAddr, veto.Required),
		veto.Field("NATSURL", c.NATSURL, veto.Required),
		veto.Field("SigningAlg", c.SigningAlg, signingAlgorithms),
		veto.Field("AccessTTL", c.AccessTTL, accessLifetime),
		veto.Field("SessionIdle", c.SessionIdle, positiveDuration, veto.Max(c.SessionMax)),
		veto.Field("SessionMax", c.SessionMax, positiveDuration),
		veto.Field("LockoutThreshold", c.LockoutThreshold, positiveCount),
		veto.Field("LockoutWindow", c.LockoutWindow, positiveDuration),
		veto.Field("LockoutDuration", c.LockoutDuration, positiveDuration),
		veto.Field("AuthRate", c.AuthRate, positiveRate),
		veto.Field("AuthBurst", c.AuthBurst, positiveCount),
		veto.Field("AuditRetention", c.AuditRetention, positiveDuration),
	)
}

func issuerTransport(value string) error {
	issuer, _ := url.Parse(value) // veto.URL has already validated the URL.
	host := issuer.Hostname()
	address, _ := netip.ParseAddr(host)
	if issuer.Scheme != "https" && !strings.EqualFold(host, "localhost") && !address.IsLoopback() {
		return veto.Fail("HTTPS_REQUIRED", "must use HTTPS or a loopback address")
	}
	return nil
}

func keyEncoding(value string) error {
	decoded, err := base64.StdEncoding.Strict().DecodeString(value)
	if err != nil || len(decoded) != 32 {
		return veto.Fail("INVALID_KEY", "must contain a base64-encoded 32-byte key")
	}
	return nil
}

func positiveRate(value float64) error {
	if !(value > 0) || math.IsInf(value, 1) {
		return veto.Fail("INVALID_RATE", "must be positive and finite")
	}
	return nil
}
