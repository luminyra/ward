package ward

import (
	"errors"
	"fmt"
	"log/slog"
	"net/netip"
	"net/url"
	"os"
	"regexp"
	"strings"
	"syscall"
	"time"

	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/codec/toml"
	"github.com/luminyra/conf"
	"github.com/luminyra/conf/consul"
	discovery "github.com/luminyra/disc/consul"
	dovenats "github.com/luminyra/dove/nats"
	"github.com/luminyra/dove/smtp"
	"github.com/luminyra/hail"
	"github.com/luminyra/obs/telemetry"
	"github.com/luminyra/resil"
	"github.com/luminyra/resil/redis"
	"github.com/luminyra/seal/safe"
	"github.com/luminyra/seal/workload"
	"github.com/luminyra/sl"
	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/adapter/beacon"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/oauth"
)

// Config is ward's configuration, secrets included. Program says where it
// is read from: a Consul key, the TOML file that -config names and WARD_
// variables, each overriding the one before. deploy/ward.toml documents
// every setting, and ward -h lists them.
//
// ward reloads it while it runs, on SIGHUP and when the Consul key changes.
// admin_token and webhooks take effect at once; every other section is
// tagged reload:"restart" and keeps its value until ward restarts, which the
// log reports.
type Config struct {
	BeaconURL    string `toml:"beacon_url" env:"BEACON_URL" reload:"restart" usage:"Beacon internal origin for invitation-only apps"`
	BeaconTokens string `toml:"beacon_tokens" env:"BEACON_TOKENS" reload:"restart" secret:"true" usage:"JSON object mapping app IDs to Beacon invitation keys"`
	// Issuer is ward's public URL, such as https://auth.example.com: the
	// iss of access tokens, whose keys are at <issuer>/.well-known/jwks.json.
	Issuer string `toml:"issuer" env:"ISSUER" required:"true" reload:"restart" usage:"ward's public URL, the iss of access tokens"`
	// LookDomain is the domain of ward and the web consoles of a deployment,
	// such as example.com for auth.example.com and ward.example.com: the
	// language and the scheme picked in one are then those of all.
	LookDomain string `toml:"look_domain" env:"LOOK_DOMAIN" reload:"restart" usage:"domain above ward and the web consoles, such as example.com, in whose cookies they share the language and the scheme; empty shares neither"`
	// AdminToken is the operator's bearer token for the admin API. Empty
	// turns the admin API off.
	AdminToken string `toml:"admin_token" env:"ADMIN_TOKEN" secret:"true" usage:"operator bearer token; empty turns the admin API off"`

	// Console lets users administer ward, in its web console.
	Console ConsoleConfig `toml:"console" env:"CONSOLE" reload:"restart"`

	Database   cask.PoolConfig  `toml:"database" env:"DATABASE" reload:"restart"`
	Redis      RedisConfig      `toml:"redis" env:"REDIS" reload:"restart"`
	HTTP       HTTPConfig       `toml:"http" env:"HTTP" reload:"restart"`
	GRPC       GRPCConfig       `toml:"grpc" env:"GRPC" reload:"restart"`
	Tokens     TokenConfig      `toml:"tokens" env:"TOKENS" reload:"restart"`
	SMTP       smtp.Config      `toml:"smtp" env:"SMTP" reload:"restart"`
	Mail       MailConfig       `toml:"mail" env:"MAIL" reload:"restart"`
	SMS        SMSConfig        `toml:"sms" env:"SMS" reload:"restart"`
	RateLimits RateLimitConfig  `toml:"rate_limits" env:"RATE_LIMITS" reload:"restart"`
	AuthCache  AuthCacheConfig  `toml:"auth_cache" env:"AUTH_CACHE" reload:"restart"`
	Authz      AuthzConfig      `toml:"authz" env:"AUTHZ" reload:"restart"`
	Factors    FactorConfig     `toml:"factors" env:"FACTORS" reload:"restart"`
	Events     EventsConfig     `toml:"events" env:"EVENTS" reload:"restart"`
	Passwords  PasswordConfig   `toml:"passwords" env:"PASSWORDS" reload:"restart"`
	WeChat     WeChatConfig     `toml:"wechat" env:"WECHAT" reload:"restart"`
	NATS       NATSConfig       `toml:"nats" env:"NATS" reload:"restart"`
	Log        sl.Config        `toml:"log" env:"LOG" reload:"restart"`
	Internal   InternalConfig   `toml:"internal" env:"INTERNAL" reload:"restart"`
	Telemetry  telemetry.Config `toml:"telemetry" env:"TELEMETRY" reload:"restart"`
	// Discovery registers ward's gRPC address in Consul while it is ready,
	// so that the services that call ward reach it as disc:///ward.
	Discovery discovery.ServiceConfig `toml:"discovery" env:"DISCOVERY" reload:"restart"`
	// Identity is ward's own identity among the platform's services: both
	// listeners serve mutual TLS with it, and with identity.tokens ward
	// learns from service tokens which service calls. With it, only coffer
	// and atoll may look principals up at /v1/authz/.
	Identity workload.Config `toml:"identity" env:"IDENTITY" reload:"restart"`
	// Services are the platform's services that ward issues service tokens.
	Services ServicesConfig `toml:"services" env:"-" reload:"restart"`
	// Machines sets up the tokens of apps' machines, such as AI agents.
	Machines MachinesConfig `toml:"machines" env:"MACHINES" reload:"restart"`
	// MCP lets MCP clients, such as Claude Code, sign users in.
	MCP MCPConfig `toml:"mcp" env:"MCP" reload:"restart"`
	// Webhooks are subscriptions of the operator's, on top of those the
	// admin API gives each app. They are read only from the file or Consul,
	// and take effect at once.
	Webhooks []WebhookConfig `toml:"webhooks" env:"-"`
	// AccessLog logs every request. Without it, ward logs only the calls it
	// fails to serve.
	AccessLog bool `toml:"access_log" env:"ACCESS_LOG" default:"true" reload:"restart" usage:"log every request; false logs only those ward fails to serve"`
}

// RedisConfig is redis.Config, whose fields ward also reads from WARD_REDIS_
// variables.
type RedisConfig struct {
	URL    string `toml:"url" env:"URL" secret:"true" usage:"redis:// or rediss:// URL; empty uses no Redis"`
	Prefix string `toml:"prefix" env:"PREFIX" usage:"start of every key written to Redis; empty is ward:"`
}

// Validate reports a URL that go-redis cannot read.
func (c RedisConfig) Validate() error { return redis.Config(c).Validate() }

// NATSConfig publishes every event that webhooks carry to NATS JetStream
// too, through an outbox in ward's database, at least once each. Without a
// URL, ward publishes nothing to NATS.
type NATSConfig struct {
	URL string `toml:"url" env:"URL" secret:"true" usage:"NATS server URL, such as nats://nats:4222; empty publishes no event to NATS"`
	// CredsFile is a NATS credentials file, for a server that asks for one.
	CredsFile string `toml:"creds_file" env:"CREDS_FILE" usage:"NATS credentials file; empty connects without"`
	// Stream is the JetStream stream that keeps the events. ward creates it
	// when it is missing, over <subject_prefix>.>.
	Stream string `toml:"stream" env:"STREAM" default:"WARD_EVENTS" usage:"JetStream stream of the events, created when missing"`
	// SubjectPrefix starts every subject: an event of type session.ended
	// of app goes to <subject_prefix>.<app>.session.ended.
	SubjectPrefix string `toml:"subject_prefix" env:"SUBJECT_PREFIX" default:"ward.events" usage:"start of every event's subject"`
	// MaxAge is how long a stream that ward creates keeps an event.
	MaxAge time.Duration `toml:"max_age" env:"MAX_AGE" default:"168h" usage:"how long a stream ward creates keeps events"`
}

// Validate checks the URL, the subject prefix and the stream's name.
func (c NATSConfig) Validate() error {
	return veto.All(
		veto.Field("url", c.URL, dovenats.CheckURL),
		veto.Field("stream", c.Stream, veto.Required, veto.Match(streamName)),
		veto.Field("subject_prefix", c.SubjectPrefix, veto.Required, veto.Match(subjectPrefix)),
		veto.Field("max_age", c.MaxAge, veto.Min(time.Minute)),
	)
}

var (
	streamName    = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
	subjectPrefix = regexp.MustCompile(`^[A-Za-z0-9_-]+(\.[A-Za-z0-9_-]+)*$`)
	webhookName   = regexp.MustCompile(`^[a-z0-9_-]{1,64}$`)
)

// WebhookConfig is a webhook of the operator's: the events of the apps it
// names, or of every app, posted to URL as an app's webhooks are.
type WebhookConfig struct {
	// Name tells the webhook apart in logs; each must be different.
	Name string `toml:"name" usage:"unique name of the webhook, of a-z, 0-9, _ and -"`
	URL  string `toml:"url" usage:"endpoint that events are posted to"`
	// Secrets sign the requests; the first signs, and each is sent a
	// signature, so that a receiver can move to a new one.
	Secrets []string `toml:"secrets" secret:"true" usage:"whsec_ secrets that sign the requests, the first of which is new"`
	// Apps limits the webhook to the events of these apps; empty takes
	// those of every app.
	Apps []string `toml:"apps" usage:"IDs of the apps whose events are posted; empty for all"`
	// EventTypes limits it to these types, each exact or a prefix ending in
	// *, such as user.*; empty takes every type.
	EventTypes []string `toml:"event_types" usage:"event types posted, such as user.* ; empty for all"`
	// Enabled turns the webhook on. One that is not enabled is posted
	// nothing and not checked, so that a half-filled or stale entry never
	// stops ward from starting.
	Enabled bool `toml:"enabled" usage:"post events to the webhook; off, it is ignored and not checked"`
}

// Validate checks one webhook, when it is enabled. Fields are named by their
// place in it.
func (c WebhookConfig) Validate() error {
	if !c.Enabled {
		return nil
	}
	return veto.All(
		veto.Field("name", c.Name, veto.Required, veto.Match(webhookName)),
		veto.Field("url", c.URL, veto.Required, func(s string) error {
			if !app.IsEndpointURL(s) {
				return veto.Fail("INVALID_URL", "must be an https URL, or an http one on a private network")
			}
			return nil
		}),
		veto.Field("secrets", c.Secrets, veto.NotEmpty, veto.Items(func(s string) error {
			if _, err := hail.ParseSecret(s); err != nil {
				return veto.Fail("INVALID_SECRET", "must be whsec_ followed by base64, as openssl rand -base64 32 makes")
			}
			return nil
		})),
		veto.Field("apps", c.Apps, veto.Items(func(s string) error {
			if _, err := uuid.Parse(s); err != nil {
				return veto.Fail("INVALID_ID", "must be an app ID")
			}
			return nil
		})),
		veto.Field("event_types", c.EventTypes, veto.Items(func(s string) error {
			if !app.ValidEventPattern(s) {
				return veto.Fail("INVALID_EVENT_TYPE", "must be an event type, or a prefix ending in *")
			}
			return nil
		})),
	)
}

// static returns the webhook as the delivery adapter takes it. It has been
// validated.
func (c WebhookConfig) static() (webhook.Static, error) {
	s := webhook.Static{Name: c.Name, URL: c.URL, EventTypes: c.EventTypes}
	for _, raw := range c.Secrets {
		secret, err := hail.ParseSecret(raw)
		if err != nil {
			return webhook.Static{}, err
		}
		s.Secrets = append(s.Secrets, secret)
	}
	for _, raw := range c.Apps {
		id, err := uuid.Parse(raw)
		if err != nil {
			return webhook.Static{}, err
		}
		s.Apps = append(s.Apps, id)
	}
	return s, nil
}

// staticWebhooks returns the operator's enabled webhooks.
func (cfg Config) staticWebhooks() ([]webhook.Static, error) {
	static := make([]webhook.Static, 0, len(cfg.Webhooks))
	for _, c := range cfg.enabledWebhooks() {
		s, err := c.static()
		if err != nil {
			return nil, err
		}
		static = append(static, s)
	}
	return static, nil
}

// InternalConfig sets up the listener of those who run ward, which serves
// /metrics, /livez and /readyz without credentials: clients must not reach
// it.
type InternalConfig struct {
	Addr     string `toml:"addr" env:"ADDR" default:":9100" usage:"listen address of /metrics, /livez and /readyz; keep it private"`
	Disabled bool   `toml:"disabled" env:"DISABLED" usage:"serve no internal listener"`
}

// HTTPConfig sets up the HTTP/JSON listener.
type HTTPConfig struct {
	Addr string `toml:"addr" env:"ADDR" default:":8080" usage:"HTTP listen address"`
	// Announce is the address of the HTTP listener that discovery registers
	// as the service ward-http, such as ward:8080, beside the gRPC address
	// it registers as ward. Empty registers no HTTP address.
	Announce string `toml:"announce" env:"ANNOUNCE" usage:"HTTP address to register in Consul as ward-http; empty for none"`
	// TrustedProxies lists the networks of reverse proxies whose
	// X-Forwarded-For ward believes.
	TrustedProxies []netip.Prefix `toml:"trusted_proxies" env:"TRUSTED_PROXIES" usage:"CIDRs of reverse proxies whose X-Forwarded-For is believed"`
}

// ServicesConfig lists the services that ward issues service tokens to, by
// the client credentials grant of its token endpoint.
type ServicesConfig struct {
	// TokenTTL is how long a service token lasts.
	TokenTTL time.Duration          `toml:"token_ttl" default:"5m" usage:"lifetime of service tokens"`
	Accounts []ServiceAccountConfig `toml:"accounts"`
}

// ServiceAccountConfig is one service that may ask for tokens.
type ServiceAccountConfig struct {
	// Name is the service's name and client ID, such as coffer.
	Name string `toml:"name" usage:"service name, the client ID"`
	// SecretHash is the hex SHA-256 of the service's secret, which ward
	// never stores.
	SecretHash string `toml:"secret_hash" secret:"true" usage:"hex SHA-256 of the service's secret"`
	// Audiences are the services it may call, the first by default.
	Audiences []string `toml:"audiences" usage:"services it may get tokens for, the first by default"`
	// Scopes are those it may ask for.
	Scopes []string `toml:"scopes" usage:"scopes it may ask for"`
}

var (
	serviceName = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	sha256Hex   = regexp.MustCompile(`^[0-9a-f]{64}$`)
)

// Validate checks one account.
func (a ServiceAccountConfig) Validate() error {
	return veto.All(
		veto.Field("name", a.Name, veto.Required, veto.Match(serviceName)),
		veto.Field("secret_hash", a.SecretHash, veto.Required, veto.Match(sha256Hex)),
		veto.Field("audiences", a.Audiences, veto.MinItems[string](1), veto.Items(veto.Match(serviceName))),
	)
}

// MachinesConfig sets up the machines of apps: principals that are not
// people, which trade an assertion signed with a key of theirs for an
// access token.
type MachinesConfig struct {
	// TokenTTL is how long a machine's access token lasts. A machine signs
	// a new assertion for the next, so there is no refresh token.
	TokenTTL time.Duration `toml:"token_ttl" env:"TOKEN_TTL" default:"15m" usage:"lifetime of machines' access tokens"`
	// EnrollmentTTL is how long an enrollment code works.
	EnrollmentTTL time.Duration `toml:"enrollment_ttl" env:"ENROLLMENT_TTL" default:"1h" usage:"how long a machine's enrollment code works"`
}

// MCPConfig lets the clients of MCP servers register themselves and sign users
// in to them, with the tokens of an app. Without resources, none may.
type MCPConfig struct {
	// RedirectURIs are the https ones that clients may ask for, each exactly,
	// as a client on the web needs. A program on the user's own computer comes
	// back to a loopback address, which needs no entry.
	RedirectURIs []string            `toml:"redirect_uris" env:"REDIRECT_URIS" usage:"https redirect URIs that MCP clients on the web may register, each exactly"`
	Resources    []MCPResourceConfig `toml:"resources" env:"-"`
}

// MCPResourceConfig is one MCP server that clients may sign in to.
type MCPResourceConfig struct {
	// URL is the server's, such as https://deck.example.com/mcp, as its
	// protected resource metadata (RFC 9728) has it.
	URL string `toml:"url" usage:"URL of the MCP server, as its metadata names it"`
	// App is the app whose access tokens the server takes.
	App string `toml:"app" usage:"app ID whose tokens the server takes; empty is the console's"`
}

func (c MCPConfig) check(console ConsoleConfig) error {
	return veto.All(
		veto.Field("mcp.redirect_uris", c.RedirectURIs, veto.Items(func(s string) error {
			if !app.IsWebRedirect(s) {
				return veto.Fail("INVALID_REDIRECT_URI", "must be an https URL without a fragment")
			}
			return nil
		})),
		veto.Field("mcp.resources", c.Resources, veto.Items(func(r MCPResourceConfig) error {
			return veto.All(
				veto.Field("url", r.URL, func(s string) error {
					if !oauth.IsResource(s) {
						return veto.Fail("INVALID_URL", "must be an https URL without a fragment, or an http one on a loopback address")
					}
					return nil
				}),
				veto.Field("app", r.App, func(s string) error {
					if s == "" {
						return nil
					}
					if _, err := app.ParseID(s); err != nil {
						return veto.Fail("INVALID_APP_ID", "must be an app ID")
					}
					return nil
				}),
			)
		}), func([]MCPResourceConfig) error {
			// What is invalid is told above.
			if found, err := c.resources(console); err == nil && len(found) < len(c.Resources) {
				return veto.Fail("DUPLICATE_URL", "must each have a url of its own")
			}
			return nil
		}),
	)
}

// resources returns the app of each resource.
func (c MCPConfig) resources(console ConsoleConfig) (oauth.Resources, error) {
	found := make(oauth.Resources, len(c.Resources))
	for _, r := range c.Resources {
		canonical, ok := oauth.CanonicalResource(r.URL)
		if !ok {
			return nil, fmt.Errorf("mcp.resources: %q is no URL of a resource", r.URL)
		}
		id, err := console.appID()
		if r.App != "" {
			id, err = app.ParseID(r.App)
		}
		if err != nil {
			return nil, fmt.Errorf("mcp.resources: %w", err)
		}
		found[canonical] = id
	}
	return found, nil
}

// GRPCConfig sets up the gRPC listener.
type GRPCConfig struct {
	Addr string `toml:"addr" env:"ADDR" default:":9090" usage:"gRPC listen address"`
}

// TokenConfig sets up access tokens and sessions.
type TokenConfig struct {
	// SigningKeys holds PEM PKCS #8 private keys; the first signs.
	SigningKeys string        `toml:"signing_keys" env:"SIGNING_KEYS" required:"true" secret:"true" usage:"PEM PKCS #8 private keys; the first signs"`
	AccessTTL   time.Duration `toml:"access_ttl" env:"ACCESS_TTL" default:"15m" usage:"access token lifetime"`
	RefreshTTL  time.Duration `toml:"refresh_ttl" env:"REFRESH_TTL" default:"720h" usage:"how long an unused session stays signed in"`
	SessionTTL  time.Duration `toml:"session_ttl" env:"SESSION_TTL" default:"2160h" usage:"longest session lifetime"`
	// RefreshReuseGrace is how long a replaced refresh token may still be
	// exchanged, so that a client whose response was lost, or browser tabs
	// refreshing at once, keep the session. Zero ends the session on any
	// reuse.
	RefreshReuseGrace time.Duration `toml:"refresh_reuse_grace" env:"REFRESH_REUSE_GRACE" default:"10s" usage:"how long a replaced refresh token still works; 0 ends the session on reuse"`
}

// The ways that mail leaves ward.
const (
	smtpTransport = "smtp"
	bellTransport = "bell"
)

// MailConfig says how mail leaves ward.
type MailConfig struct {
	// Transport is smtp, through the server of the smtp section, or bell,
	// through bell. ward never changes from one to the other by itself. The
	// smtp section stays required with bell, ready to change back to.
	Transport string     `toml:"transport" env:"TRANSPORT" default:"smtp" usage:"how mail is sent: smtp, through the smtp section's server, or bell"`
	Bell      BellConfig `toml:"bell" env:"BELL"`
}

// BellConfig locates bell, the notification service, for mail.transport
// bell. With another transport neither setting is checked.
type BellConfig struct {
	// URL is where bell takes ward's mail, on its internal listener.
	URL string `toml:"url" env:"URL" usage:"bell's endpoint for ward's mail, such as http://bell.internal:9100/hooks/ward/mail"`
	// Secret signs the requests, one of bell's ward.mail.secrets.
	Secret string `toml:"secret" env:"SECRET" secret:"true" usage:"whsec_ secret that signs mail handed to bell"`
}

// SMSConfig names the endpoint that texts one-time codes to phones, as
// ward talks to no SMS provider itself. Unless it is enabled, ward sends no
// code to a phone number, and the URL and secret are not checked.
type SMSConfig struct {
	Enabled bool `toml:"enabled" env:"ENABLED" usage:"text codes through sms.url; off, sms.url and sms.secret are ignored and not checked"`
	// URL is required when enabled.
	URL string `toml:"url" env:"URL" usage:"endpoint that texts codes, posted a signed request"`
	// Secret signs the requests, as Standard Webhooks describes.
	Secret string `toml:"secret" env:"SECRET" secret:"true" usage:"whsec_ secret that signs requests to sms.url"`
}

// FactorConfig sets up second factors. Authenticator secrets, which ward must
// read back, are kept encrypted with these keys. Without one, no user can turn
// an authenticator on, and those who have one are still asked for it, and can
// give only a recovery code.
type FactorConfig struct {
	EncryptionKeys string `toml:"encryption_keys" env:"ENCRYPTION_KEYS" secret:"true" usage:"base64 32-byte keys that encrypt authenticator secrets, the first of which encrypts; empty lets no one turn one on"`
}

// keyring returns the keys that seal authenticator secrets, as
// github.com/luminyra/seal/safe writes them, or nil without a key. The first
// key seals; each may be named, as in "2:<key> 1:<key>".
func (c FactorConfig) keyring() (*safe.Keyring, error) {
	if strings.TrimSpace(c.EncryptionKeys) == "" {
		return nil, nil
	}
	return safe.ParseKeyring(c.EncryptionKeys)
}

// EventsConfig sets how long the record of what happened to accounts is
// kept.
type EventsConfig struct {
	Retention time.Duration `toml:"retention" env:"RETENTION" default:"2160h" usage:"how long security events are kept"`
}

// PasswordConfig sets up what new passwords are checked against.
type PasswordConfig struct {
	// BreachCheckURL is a range API such as Have I Been Pwned's, which is
	// sent the first five characters of a new password's SHA-1 hash. Empty
	// checks nothing.
	BreachCheckURL string `toml:"breach_check_url" env:"BREACH_CHECK_URL" usage:"range API that new passwords are checked with; empty checks nothing"`
}

// WeChatConfig says where WeChat is, for the apps' WeChat providers. Only a
// fake of WeChat, for development and tests, needs other URLs than WeChat's.
type WeChatConfig struct {
	// OpenURL is where browsers sign in, https://open.weixin.qq.com.
	OpenURL string `toml:"open_url" env:"OPEN_URL" usage:"where browsers sign in with WeChat; empty is https://open.weixin.qq.com"`
	// APIURL is where ward trades codes, https://api.weixin.qq.com.
	APIURL string `toml:"api_url" env:"API_URL" usage:"WeChat's API that ward trades codes at; empty is https://api.weixin.qq.com"`
	// Timeout bounds each call to WeChat's API.
	Timeout time.Duration `toml:"timeout" env:"TIMEOUT" default:"5s" usage:"time allowed for each call to WeChat's API"`
}

// RateLimitConfig limits end users, each written "rate/period burst=n".
// Each ward instance counts the calls of a client address on its own, for up
// to MaxKeys addresses; the database, or Redis, counts those on an account
// for all of them, as burst calls in the time the burst takes to come back.
type RateLimitConfig struct {
	ClientIP resil.LimiterConfig `toml:"client_ip" env:"CLIENT_IP" default:"60/1m burst=30" usage:"calls per end-user address"`
	Login    LoginLimitConfig    `toml:"login" env:"LOGIN"`
	Mail     MailLimitConfig     `toml:"mail" env:"MAIL"`
	Codes    CodeLimitConfig     `toml:"codes" env:"CODES"`
	Factors  FactorLimitConfig   `toml:"factors" env:"FACTORS"`
	Texts    TextLimitConfig     `toml:"texts" env:"TEXTS"`
	// DeviceLogins are the sign-ins that wait for an approval elsewhere.
	DeviceLogins DeviceLoginLimitConfig `toml:"device_logins" env:"DEVICE_LOGINS"`
	// MachineTokens counts the token requests of one machine, whatever key
	// or address it asks from, once its assertion is verified.
	MachineTokens resil.LimiterConfig `toml:"machine_tokens" env:"MACHINE_TOKENS" default:"120/1h burst=30" usage:"token requests of one machine"`
	// ClientRegistrations counts the MCP clients that one client address
	// registers.
	ClientRegistrations resil.LimiterConfig `toml:"client_registrations" env:"CLIENT_REGISTRATIONS" default:"30/1h burst=30" usage:"MCP clients registered from one client address"`
	// ServiceLookups counts the callers that a platform service, one that
	// identity knows, asks about at /v1/authz/, each on its own. Calls to
	// that API without a service identity count against ClientIP.
	ServiceLookups resil.LimiterConfig `toml:"service_lookups" env:"SERVICE_LOOKUPS" default:"1200/1m burst=200" usage:"lookups of one caller by one platform service at /v1/authz/"`
	MaxKeys        int                 `toml:"max_keys" env:"MAX_KEYS" default:"100000" usage:"client addresses remembered"`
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
	PerSource  resil.LimiterConfig `toml:"per_source" env:"PER_SOURCE" default:"10/1h burst=10" usage:"sign-in attempts per account from one client address"`
	PerAccount resil.LimiterConfig `toml:"per_account" env:"PER_ACCOUNT" default:"50/1h burst=50" usage:"sign-in attempts per account from all addresses"`
}

// MailLimitConfig limits the mail sent to an address, as LoginLimitConfig
// limits sign-in attempts.
type MailLimitConfig struct {
	PerSource  resil.LimiterConfig `toml:"per_source" env:"PER_SOURCE" default:"5/1h burst=3" usage:"emails per address requested from one client address"`
	PerAccount resil.LimiterConfig `toml:"per_account" env:"PER_ACCOUNT" default:"10/1h burst=6" usage:"emails per address requested from all addresses"`
}

// CodeLimitConfig limits the entries of one-time codes, right or wrong, which
// is what bounds guessing six digits. PerSource and PerAccount count them per
// address or number a code was sent to, as LoginLimitConfig does per account;
// PerAddress counts those of one client address whatever they were sent to.
type CodeLimitConfig struct {
	PerSource  resil.LimiterConfig `toml:"per_source" env:"PER_SOURCE" default:"10/24h burst=10" usage:"codes entered per address or number from one client address"`
	PerAccount resil.LimiterConfig `toml:"per_account" env:"PER_ACCOUNT" default:"30/24h burst=30" usage:"codes entered per address or number from all addresses"`
	PerAddress resil.LimiterConfig `toml:"per_address" env:"PER_ADDRESS" default:"300/24h burst=300" usage:"codes entered from one client address"`
}

// FactorLimitConfig limits the entries of second factors, right or wrong, per
// account and password, as CodeLimitConfig limits one-time codes.
type FactorLimitConfig struct {
	PerSource  resil.LimiterConfig `toml:"per_source" env:"PER_SOURCE" default:"20/24h burst=20" usage:"second factors entered for an account from one client address"`
	PerAccount resil.LimiterConfig `toml:"per_account" env:"PER_ACCOUNT" default:"30/24h burst=30" usage:"second factors entered for an account from all addresses"`
	PerAddress resil.LimiterConfig `toml:"per_address" env:"PER_ADDRESS" default:"300/24h burst=300" usage:"second factors entered from one client address"`
}

// TextLimitConfig limits the text messages, which cost money, on top of the
// limits per number that MailLimitConfig sets for codes. PerSource counts the
// texts that one client address causes, and those that one signed-in user
// does; PerApp all of an app's.
type TextLimitConfig struct {
	PerSource resil.LimiterConfig `toml:"per_source" env:"PER_SOURCE" default:"10/1h burst=5" usage:"texts caused by one client address or signed-in user"`
	PerApp    resil.LimiterConfig `toml:"per_app" env:"PER_APP" default:"600/1h burst=300" usage:"texts of one app"`
}

// DeviceLoginLimitConfig limits the sign-ins that wait on one device for their
// approval on another. PerAddress counts those begun from one client address,
// where every open sign-in page begins another each few minutes; Polls the
// calls that ask how one stands, which each instance counts on its own.
type DeviceLoginLimitConfig struct {
	PerAddress resil.LimiterConfig `toml:"per_address" env:"PER_ADDRESS" default:"600/1h burst=200" usage:"sign-ins awaiting another device begun from one client address"`
	Polls      resil.LimiterConfig `toml:"polls" env:"POLLS" default:"600/1m burst=120" usage:"calls from one client address that ask how such a sign-in stands"`
}

// AuthzConfig sets up /v1/authz/, where services that keep their own
// permissions, such as coffer and atoll, look up who the holder of an access
// token is and which roles they and others have now.
type AuthzConfig struct {
	Enabled bool `toml:"enabled" env:"ENABLED" usage:"let services, such as coffer and atoll, look up principals at /v1/authz/; off answers 404 with the reason AUTHZ_DISABLED"`
}

// AuthCacheConfig sets up the cache of the lookups that identify callers
// and check browser origins. Each ward instance keeps its own: a change to
// an app made through another instance shows here after at most TTL, and a
// revoked secret key stops working here after at most SecretKeyTTL.
// Changes made through this instance show at once.
type AuthCacheConfig struct {
	TTL          time.Duration `toml:"ttl" env:"TTL" default:"30s" usage:"how long apps and origin checks are reused"`
	SecretKeyTTL time.Duration `toml:"secret_key_ttl" env:"SECRET_KEY_TTL" default:"5s" usage:"how long secret keys are reused; bounds how long another instance accepts a revoked key"`
	Capacity     int           `toml:"capacity" env:"CAPACITY" default:"10000" usage:"entries per cache, unknown apps and keys included"`
}

// Program returns how ward reads its configuration: from the Consul key
// that WARD_CONSUL_KEY names, at WARD_CONSUL_ADDR with WARD_CONSUL_TOKEN,
// when it is set, then the file that -config or WARD_CONFIG names, then
// WARD_ variables, a secret's also from the file its _FILE variable names.
// It returns the triggers that reload it besides SIGHUP: a change of the
// Consul key. lookup reads the environment; nil reads the process's.
func Program(lookup func(string) (string, bool)) (conf.Program, []conf.Trigger) {
	if lookup == nil {
		lookup = os.LookupEnv
	}
	p := program
	p.Env, p.Lookup = true, lookup
	p.Sources = []conf.Source{retiredVariable(lookup)}
	return consul.WithKVFromEnv(p)
}

// LoadConfig reads the configuration of the ward command run with args,
// once, as Program says. It reports every problem at once, and returns an
// error wrapping flag.ErrHelp after -h printed the help.
func LoadConfig(args []string, lookup func(string) (string, bool)) (Config, error) {
	p, _ := Program(lookup)
	return p.Load[Config](args)
}

// WatchConfig reads the configuration as LoadConfig does, and reloads it
// while Live.Run runs: on SIGHUP, and when the Consul key changes.
func WatchConfig(args []string, lookup func(string) (string, bool)) (*conf.Live[Config], error) {
	p, triggers := Program(lookup)
	return p.Watch[Config](args, append(triggers, conf.Signal(syscall.SIGHUP))...)
}

var program = conf.Program{Name: "ward", Decode: decode, Keys: "toml"}

// errCofferOrigin says what became of coffer_origin. Empty, it was off.
var errCofferOrigin = errors.New("coffer_origin is gone, as ward calls coffer no more: remove it, and to serve /v1/authz/ to coffer or atoll set enabled = true under [authz] (WARD_AUTHZ_ENABLED)")

// decode reads TOML, and tells who still sets coffer_origin what to do.
func decode(data []byte, v any) error {
	err := toml.Unmarshal(data, v)
	if err != nil && strings.Contains(err.Error(), `unknown key "coffer_origin"`) {
		return errors.Join(err, errCofferOrigin)
	}
	return err
}

// retiredVariable reports WARD_COFFER_ORIGIN, which would otherwise be
// ignored like any variable that ward does not read.
func retiredVariable(lookup func(string) (string, bool)) conf.Source {
	return func(any) error {
		if _, ok := lookup("WARD_COFFER_ORIGIN"); ok {
			return fmt.Errorf("WARD_COFFER_ORIGIN: %w", errCofferOrigin)
		}
		return nil
	}
}

// LogValue logs the configuration under the keys of the file, with the
// secrets hidden.
func (cfg Config) LogValue() slog.Value { return program.Redact(cfg) }

// Validate checks what the sections do not check themselves. Fields are
// named by their place in the TOML file.
func (cfg Config) Validate() error {
	positive := veto.Min(time.Second)
	return veto.All(
		veto.Field("issuer", cfg.Issuer, issuer),
		veto.Field("look_domain", cfg.LookDomain, cfg.aboveIssuer),
		veto.Field("admin_token", cfg.AdminToken, adminToken),
		veto.Field("beacon_tokens", cfg.BeaconTokens, beaconTokens),
		cfg.Console.check(),
		veto.Field("tokens.access_ttl", cfg.Tokens.AccessTTL, positive, veto.Max(24*time.Hour)),
		veto.Field("tokens.refresh_ttl", cfg.Tokens.RefreshTTL, positive),
		veto.Field("tokens.session_ttl", cfg.Tokens.SessionTTL, veto.Min(cfg.Tokens.RefreshTTL)),
		veto.Field("tokens.refresh_reuse_grace", cfg.Tokens.RefreshReuseGrace, veto.Between(0, time.Minute)),
		veto.Field("rate_limits.max_keys", cfg.RateLimits.MaxKeys, veto.Min(1)),
		veto.Field("events.retention", cfg.Events.Retention, positive),
		cfg.MCP.check(cfg.Console),
		cfg.Mail.check(),
		cfg.SMS.check(),
		veto.Field("factors.encryption_keys", cfg.Factors.EncryptionKeys, encryptionKeys),
		veto.Field("passwords.breach_check_url", cfg.Passwords.BreachCheckURL, rangeAPI),
		veto.Field("wechat.open_url", cfg.WeChat.OpenURL, weChatURL),
		veto.Field("wechat.api_url", cfg.WeChat.APIURL, weChatURL),
		veto.Field("wechat.timeout", cfg.WeChat.Timeout, positive, veto.Max(time.Minute)),
		veto.Field("auth_cache.ttl", cfg.AuthCache.TTL, positive, veto.Max(5*time.Minute)),
		veto.Field("auth_cache.secret_key_ttl", cfg.AuthCache.SecretKeyTTL, positive, veto.Max(cfg.AuthCache.TTL)),
		veto.Field("auth_cache.capacity", cfg.AuthCache.Capacity, veto.Min(1)),
		cfg.checkPrometheus(),
		veto.Field("services.token_ttl", cfg.Services.TokenTTL, positive, veto.Max(time.Hour)),
		veto.Field("machines.token_ttl", cfg.Machines.TokenTTL, veto.Min(time.Minute), veto.Max(24*time.Hour)),
		veto.Field("machines.enrollment_ttl", cfg.Machines.EnrollmentTTL, veto.Min(time.Minute), veto.Max(7*24*time.Hour)),
		veto.Field("services.accounts", cfg.Services.Accounts, veto.Items(ServiceAccountConfig.Validate)),
		// conf checks no struct in a slice: each webhook is checked here,
		// and only the enabled ones count.
		veto.Field("webhooks", cfg.Webhooks, veto.Items(WebhookConfig.Validate)),
		veto.Field("webhooks", cfg.enabledWebhooks(), veto.MaxItems[WebhookConfig](app.MaxWebhooks), uniqueNames),
	)
}

var lookDomain = regexp.MustCompile(`^[a-z0-9-]+(\.[a-z0-9-]+)+$`)

// aboveIssuer accepts the domains that ward's host may set a cookie for. A
// browser refuses some more, those that others register names in, such as co.uk.
func (cfg Config) aboveIssuer(domain string) error {
	if domain == "" {
		return nil
	}
	u, err := url.Parse(cfg.Issuer)
	if err != nil {
		return nil //nolint:nilerr // The check of the issuer says so.
	}
	host := strings.ToLower(u.Hostname())
	_, notIP := netip.ParseAddr(host)
	if !lookDomain.MatchString(domain) || notIP == nil || host != domain && !strings.HasSuffix(host, "."+domain) {
		return veto.Fail("INVALID_DOMAIN", "must be the issuer's host or a domain above it, such as example.com, in lower case")
	}
	return nil
}

// ConsoleConfig says which users are operators besides the holder of the
// admin token: those signed in to App who hold one of Roles in it.
type ConsoleConfig struct {
	App   string   `toml:"app" env:"APP" usage:"app ID whose users with one of console.roles administer ward, in its web console; empty is the console app that ward bootstrap creates"`
	Roles []string `toml:"roles" env:"ROLES" default:"ward.admin" usage:"roles in console.app that make a user an operator"`
}

// appID is App, or that of the app that ward bootstrap creates.
func (c ConsoleConfig) appID() (uuid.UUID, error) {
	if c.App == "" {
		return app.ConsoleID, nil
	}
	return app.ParseID(c.App)
}

func (c ConsoleConfig) check() error {
	return veto.All(
		veto.Field("console.app", c.App, func(string) error {
			if _, err := c.appID(); err != nil {
				return veto.Fail("INVALID_APP_ID", "must be an app ID")
			}
			return nil
		}),
		veto.Field("console.roles", c.Roles, veto.MinItems[string](1), veto.Items(veto.Required[string])),
	)
}

// enabledWebhooks returns the operator's webhooks that are enabled.
func (cfg Config) enabledWebhooks() []WebhookConfig {
	var on []WebhookConfig
	for _, c := range cfg.Webhooks {
		if c.Enabled {
			on = append(on, c)
		}
	}
	return on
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

// uniqueNames requires a different name of each enabled webhook.
func uniqueNames(hooks []WebhookConfig) error {
	seen := map[string]bool{}
	for _, h := range hooks {
		if seen[h.Name] {
			return veto.Fail("DUPLICATE_NAME", "names "+h.Name+" twice")
		}
		seen[h.Name] = true
	}
	return nil
}

// adminToken accepts an empty token, which disables the admin API, or a
// long one that cannot be mistaken for an app's secret key.
func adminToken(token string) error {
	if token == "" {
		return nil
	}
	if strings.HasPrefix(token, "sk_") || strings.HasPrefix(token, app.ReadOnlyKeyPrefix) {
		return veto.Fail("RESERVED_PREFIX", "must not start with sk_ or rk_")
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

// weChatURL accepts WeChat's own, as empty, or another, as of a fake: https,
// or http on a private network.
func weChatURL(s string) error {
	if s != "" && (!app.IsEndpointURL(s) || strings.ContainsAny(s, "?#")) {
		return veto.Fail("INVALID_URL", "must be an https URL, or an http one on a private network")
	}
	return nil
}

// beaconTokens accepts no key, or keys by app ID.
func beaconTokens(s string) error {
	if _, err := beacon.ParseTokens(s); err != nil {
		return veto.Fail("INVALID_JSON", "must be a JSON object of app IDs and their Beacon invitation keys")
	}
	return nil
}

// encryptionKeys accepts no key, or keys that can seal secrets.
func encryptionKeys(s string) error {
	if _, err := (FactorConfig{EncryptionKeys: s}).keyring(); err != nil {
		return veto.Fail("INVALID_SECRET", "must be 32 bytes in base64 each, as openssl rand -base64 32 makes")
	}
	return nil
}

// check requires a known transport and, for bell, where it is and a secret
// that signs, by the rules for webhooks.
func (c MailConfig) check() error {
	if c.Transport != bellTransport {
		return veto.Field("mail.transport", c.Transport, veto.OneOf(smtpTransport, bellTransport))
	}
	return veto.All(endpointURL("mail.bell.url", c.Bell.URL), signingSecret("mail.bell.secret", c.Bell.Secret))
}

// endpoint is where bell takes mail.
func (c BellConfig) endpoint() (hail.Endpoint, error) {
	secret, err := hail.ParseSecret(c.Secret)
	if err != nil {
		return hail.Endpoint{}, err
	}
	return hail.Endpoint{URL: c.URL, Secrets: []hail.Secret{secret}}, nil
}

// endpointURL requires a URL that ward may post to, by the rule for
// webhooks.
func endpointURL(field, s string) error {
	return veto.Field(field, s, veto.Required, func(s string) error {
		if !app.IsEndpointURL(s) {
			return veto.Fail("INVALID_URL", "must be an https URL, or an http one on a private network")
		}
		return nil
	})
}

// signingSecret requires a secret that signs webhooks.
func signingSecret(field, s string) error {
	return veto.Field(field, s, veto.Required, func(s string) error {
		if _, err := hail.ParseSecret(s); err != nil {
			return veto.Fail("INVALID_SECRET", "must be whsec_ followed by base64, as openssl rand -base64 32 makes")
		}
		return nil
	})
}

// check requires, when the endpoint is enabled, a URL that ward may post
// codes to, by the rule for webhooks, and a secret that signs. Off, neither
// is checked.
func (c SMSConfig) check() error {
	if !c.Enabled {
		return nil
	}
	return veto.All(endpointURL("sms.url", c.URL), signingSecret("sms.secret", c.Secret))
}

// endpoint is where text messages go; it has no URL when the endpoint is not
// enabled.
func (c SMSConfig) endpoint() (hail.Endpoint, error) {
	if !c.Enabled {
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
