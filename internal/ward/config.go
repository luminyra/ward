package ward

import (
	"log/slog"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/luminyra/cask"
	"github.com/luminyra/codec/yaml"
	"github.com/luminyra/conf"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/hail"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/resil/redis"
	"github.com/luminyra/sl"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/adapter/secretbox"
	"github.com/luminyra/ward/internal/domain/app"
)

// Config is ward's configuration, secrets included, read from the YAML
// file that -config names and nothing else: the environment plays no part.
// deploy/ward.yaml documents every setting, and ward -h lists them.
type Config struct {
	// Issuer is ward's public URL, such as https://auth.example.com: the
	// iss of access tokens, whose keys are at <issuer>/.well-known/jwks.json.
	Issuer string `yaml:"issuer" required:"true" usage:"ward's public URL, the iss of access tokens"`
	// AdminToken is the operator's bearer token for the admin API. Empty
	// turns the admin API off.
	AdminToken string `yaml:"admin_token" secret:"true" usage:"operator bearer token; empty turns the admin API off"`

	Database   cask.PoolConfig  `yaml:"database"`
	Redis      redis.Config     `yaml:"redis"`
	HTTP       HTTPConfig       `yaml:"http"`
	GRPC       GRPCConfig       `yaml:"grpc"`
	Tokens     TokenConfig      `yaml:"tokens"`
	SMTP       smtp.Config      `yaml:"smtp"`
	SMS        SMSConfig        `yaml:"sms"`
	RateLimits RateLimitConfig  `yaml:"rate_limits"`
	AuthCache  AuthCacheConfig  `yaml:"auth_cache"`
	Factors    FactorConfig     `yaml:"factors"`
	Events     EventsConfig     `yaml:"events"`
	Passwords  PasswordConfig   `yaml:"passwords"`
	Log        sl.Config        `yaml:"log"`
	Internal   InternalConfig   `yaml:"internal"`
	Telemetry  telemetry.Config `yaml:"telemetry"`
	// AccessLog logs every request. Without it, ward logs only the calls it
	// fails to serve.
	AccessLog bool `yaml:"access_log" default:"true" usage:"log every request; false logs only those ward fails to serve"`
}

// InternalConfig sets up the listener of those who run ward, which serves
// /metrics, /livez and /readyz without credentials: clients must not reach
// it.
type InternalConfig struct {
	Addr     string `yaml:"addr" default:":9100" usage:"listen address of /metrics, /livez and /readyz; keep it private"`
	Disabled bool   `yaml:"disabled" usage:"serve no internal listener"`
}

// HTTPConfig sets up the HTTP/JSON listener.
type HTTPConfig struct {
	Addr string `yaml:"addr" default:":8080" usage:"HTTP listen address"`
	// TrustedProxies lists the networks of reverse proxies whose
	// X-Forwarded-For ward believes.
	TrustedProxies []netip.Prefix `yaml:"trusted_proxies" usage:"CIDRs of reverse proxies whose X-Forwarded-For is believed"`
}

// GRPCConfig sets up the gRPC listener.
type GRPCConfig struct {
	Addr string `yaml:"addr" default:":9090" usage:"gRPC listen address"`
}

// TokenConfig sets up access tokens and sessions.
type TokenConfig struct {
	// SigningKeys holds PEM PKCS #8 private keys; the first signs.
	SigningKeys string        `yaml:"signing_keys" required:"true" secret:"true" usage:"PEM PKCS #8 private keys; the first signs"`
	AccessTTL   time.Duration `yaml:"access_ttl" default:"15m" usage:"access token lifetime"`
	RefreshTTL  time.Duration `yaml:"refresh_ttl" default:"720h" usage:"how long an unused session stays signed in"`
	SessionTTL  time.Duration `yaml:"session_ttl" default:"2160h" usage:"longest session lifetime"`
	// RefreshReuseGrace is how long a replaced refresh token may still be
	// exchanged, so that a client whose response was lost, or browser tabs
	// refreshing at once, keep the session. Zero ends the session on any
	// reuse.
	RefreshReuseGrace time.Duration `yaml:"refresh_reuse_grace" default:"10s" usage:"how long a replaced refresh token still works; 0 ends the session on reuse"`
}

// SMSConfig names the endpoint that texts one-time codes to phones, as
// ward talks to no SMS provider itself. Without one, ward sends no code to a
// phone number.
type SMSConfig struct {
	URL string `yaml:"url" usage:"endpoint that texts codes, posted a signed request; empty sends none"`
	// Secret signs the requests, as Standard Webhooks describes.
	Secret string `yaml:"secret" secret:"true" usage:"whsec_ secret that signs requests to sms.url"`
}

// FactorConfig sets up second factors. Authenticator secrets, which ward must
// read back, are kept encrypted with these keys. Without one, no user can turn
// an authenticator on, and those who have one are still asked for it, and can
// give only a recovery code.
type FactorConfig struct {
	EncryptionKeys string `yaml:"encryption_keys" secret:"true" usage:"base64 32-byte keys that encrypt authenticator secrets, the first of which encrypts; empty lets no one turn one on"`
}

// EventsConfig sets how long the record of what happened to accounts is
// kept.
type EventsConfig struct {
	Retention time.Duration `yaml:"retention" default:"2160h" usage:"how long security events are kept"`
}

// PasswordConfig sets up what new passwords are checked against.
type PasswordConfig struct {
	// BreachCheckURL is a range API such as Have I Been Pwned's, which is
	// sent the first five characters of a new password's SHA-1 hash. Empty
	// checks nothing.
	BreachCheckURL string `yaml:"breach_check_url" usage:"range API that new passwords are checked with; empty checks nothing"`
}

// RateLimitConfig limits end users, each written "rate/period burst=n".
// Each ward instance counts the calls of a client address on its own, for up
// to MaxKeys addresses; the database, or Redis, counts those on an account
// for all of them, as burst calls in the time the burst takes to come back.
type RateLimitConfig struct {
	ClientIP resil.LimiterConfig `yaml:"client_ip" default:"60/1m burst=30" usage:"calls per end-user address"`
	Login    LoginLimitConfig    `yaml:"login"`
	Mail     MailLimitConfig     `yaml:"mail"`
	Codes    CodeLimitConfig     `yaml:"codes"`
	Factors  FactorLimitConfig   `yaml:"factors"`
	Texts    TextLimitConfig     `yaml:"texts"`
	MaxKeys  int                 `yaml:"max_keys" default:"100000" usage:"client addresses remembered"`
}

// LoginLimitConfig limits sign-in attempts on an account. PerSource
// counts the attempts from one client address, an IPv6 address by its /64,
// and stops one source guessing a password; PerAccount counts them from
// everywhere and stops many sources guessing together. A source that
// PerSource stops spends nothing of PerAccount, so locking an account out
// of every source takes PerAccount's burst divided by PerSource's in
// sources. Calls with no client address, from a backend that reports
// none, count against PerAccount alone.
type LoginLimitConfig struct {
	PerSource  resil.LimiterConfig `yaml:"per_source" default:"10/1h burst=10" usage:"sign-in attempts per account from one client address"`
	PerAccount resil.LimiterConfig `yaml:"per_account" default:"50/1h burst=50" usage:"sign-in attempts per account from all addresses"`
}

// MailLimitConfig limits the mail sent to an address, as LoginLimitConfig
// limits sign-in attempts.
type MailLimitConfig struct {
	PerSource  resil.LimiterConfig `yaml:"per_source" default:"5/1h burst=3" usage:"emails per address requested from one client address"`
	PerAccount resil.LimiterConfig `yaml:"per_account" default:"10/1h burst=6" usage:"emails per address requested from all addresses"`
}

// CodeLimitConfig limits the entries of one-time codes, right or wrong, which
// is what bounds guessing six digits. PerSource and PerAccount count them per
// address or number a code was sent to, as LoginLimitConfig does per account;
// PerAddress counts those of one client address whatever they were sent to.
type CodeLimitConfig struct {
	PerSource  resil.LimiterConfig `yaml:"per_source" default:"10/24h burst=10" usage:"codes entered per address or number from one client address"`
	PerAccount resil.LimiterConfig `yaml:"per_account" default:"30/24h burst=30" usage:"codes entered per address or number from all addresses"`
	PerAddress resil.LimiterConfig `yaml:"per_address" default:"300/24h burst=300" usage:"codes entered from one client address"`
}

// FactorLimitConfig limits the entries of second factors, right or wrong, per
// account and password, as CodeLimitConfig limits one-time codes.
type FactorLimitConfig struct {
	PerSource  resil.LimiterConfig `yaml:"per_source" default:"20/24h burst=20" usage:"second factors entered for an account from one client address"`
	PerAccount resil.LimiterConfig `yaml:"per_account" default:"30/24h burst=30" usage:"second factors entered for an account from all addresses"`
	PerAddress resil.LimiterConfig `yaml:"per_address" default:"300/24h burst=300" usage:"second factors entered from one client address"`
}

// TextLimitConfig limits the text messages, which cost money, on top of the
// limits per number that MailLimitConfig sets for codes. PerSource counts the
// texts that one client address causes, and those that one signed-in user
// does; PerApp all of an app's.
type TextLimitConfig struct {
	PerSource resil.LimiterConfig `yaml:"per_source" default:"10/1h burst=5" usage:"texts caused by one client address or signed-in user"`
	PerApp    resil.LimiterConfig `yaml:"per_app" default:"600/1h burst=300" usage:"texts of one app"`
}

// AuthCacheConfig sets up the cache of the lookups that identify callers
// and check browser origins. Each ward instance keeps its own: a change to
// an app made through another instance shows here after at most TTL, and a
// revoked secret key stops working here after at most SecretKeyTTL.
// Changes made through this instance show at once.
type AuthCacheConfig struct {
	TTL          time.Duration `yaml:"ttl" default:"30s" usage:"how long apps and origin checks are reused"`
	SecretKeyTTL time.Duration `yaml:"secret_key_ttl" default:"5s" usage:"how long secret keys are reused; bounds how long another instance accepts a revoked key"`
	Capacity     int           `yaml:"capacity" default:"10000" usage:"entries per cache, unknown apps and keys included"`
}

// LoadConfig reads the configuration of the ward command run with args.
// It reports every problem at once, and returns an error wrapping
// flag.ErrHelp after -h printed the help.
func LoadConfig(args []string) (Config, error) {
	return program.Load[Config](args)
}

var program = conf.Program{Name: "ward", Decode: yaml.Unmarshal, Keys: "yaml"}

// LogValue logs the configuration under the keys of the file, with the
// secrets hidden.
func (cfg Config) LogValue() slog.Value { return program.Redact(cfg) }

// Validate checks what the sections do not check themselves. Fields are
// named by their place in the YAML file.
func (cfg Config) Validate() error {
	positive := veto.Min(time.Second)
	return veto.All(
		veto.Field("issuer", cfg.Issuer, issuer),
		veto.Field("admin_token", cfg.AdminToken, adminToken),
		veto.Field("tokens.access_ttl", cfg.Tokens.AccessTTL, positive, veto.Max(24*time.Hour)),
		veto.Field("tokens.refresh_ttl", cfg.Tokens.RefreshTTL, positive),
		veto.Field("tokens.session_ttl", cfg.Tokens.SessionTTL, veto.Min(cfg.Tokens.RefreshTTL)),
		veto.Field("tokens.refresh_reuse_grace", cfg.Tokens.RefreshReuseGrace, veto.Between(0, time.Minute)),
		veto.Field("rate_limits.max_keys", cfg.RateLimits.MaxKeys, veto.Min(1)),
		veto.Field("events.retention", cfg.Events.Retention, positive),
		veto.Field("sms.url", cfg.SMS.URL, smsEndpoint),
		cfg.SMS.checkSecret(),
		veto.Field("factors.encryption_keys", cfg.Factors.EncryptionKeys, encryptionKeys),
		veto.Field("passwords.breach_check_url", cfg.Passwords.BreachCheckURL, rangeAPI),
		veto.Field("auth_cache.ttl", cfg.AuthCache.TTL, positive, veto.Max(5*time.Minute)),
		veto.Field("auth_cache.secret_key_ttl", cfg.AuthCache.SecretKeyTTL, positive, veto.Max(cfg.AuthCache.TTL)),
		veto.Field("auth_cache.capacity", cfg.AuthCache.Capacity, veto.Min(1)),
		cfg.checkPrometheus(),
	)
}

// checkPrometheus requires the listener that serves the metrics, when they
// are asked for.
func (cfg Config) checkPrometheus() error {
	if !cfg.Telemetry.Prometheus || !cfg.Internal.Disabled {
		return nil
	}
	return veto.Field("telemetry.prometheus", true, func(bool) error {
		return veto.Fail("NOT_SERVED", "needs the internal listener, which serves /metrics")
	})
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

// rangeAPI accepts an empty URL, which checks no password, or an absolute
// http(s) one that a hash prefix can be appended to.
func rangeAPI(s string) error {
	if s != "" && !isBaseURL(s) {
		return veto.Fail("INVALID_URL", "must be a URL such as https://api.pwnedpasswords.com/range")
	}
	return nil
}

// encryptionKeys accepts no key, or keys that can seal secrets.
func encryptionKeys(s string) error {
	if _, err := secretbox.New(s); err != nil {
		return veto.Fail("INVALID_SECRET", "must be 32 bytes in base64 each, as openssl rand -base64 32 makes")
	}
	return nil
}

// smsEndpoint accepts an empty URL, which sends no text, or one that ward
// may post codes to, by the rule for webhooks.
func smsEndpoint(s string) error {
	if s != "" && !app.IsEndpointURL(s) {
		return veto.Fail("INVALID_URL", "must be an https URL, or an http one on a private network")
	}
	return nil
}

// checkSecret requires a secret that signs, when there is an endpoint.
func (c SMSConfig) checkSecret() error {
	if c.URL == "" {
		return nil
	}
	return veto.Field("sms.secret", c.Secret, veto.Required, func(s string) error {
		if _, err := hail.ParseSecret(s); err != nil {
			return veto.Fail("INVALID_SECRET", "must be whsec_ followed by base64, as openssl rand -base64 32 makes")
		}
		return nil
	})
}

// endpoint is where text messages go; it has no URL when none is configured.
func (c SMSConfig) endpoint() (hail.Endpoint, error) {
	if c.URL == "" {
		return hail.Endpoint{}, nil
	}
	secret, err := hail.ParseSecret(c.Secret)
	if err != nil {
		return hail.Endpoint{}, err
	}
	return hail.Endpoint{URL: c.URL, Secrets: []hail.Secret{secret}}, nil
}

// isBaseURL reports whether s is an absolute http(s) URL without a query or
// fragment.
func isBaseURL(s string) bool {
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Host != "" && u.RawQuery == "" && u.Fragment == ""
}

// issuer accepts an absolute http(s) URL without a query or fragment. An
// empty issuer is left to the required tag.
func issuer(s string) error {
	if s != "" && !isBaseURL(s) {
		return veto.Fail("INVALID_ISSUER", "must be a URL such as https://auth.example.com")
	}
	return nil
}
