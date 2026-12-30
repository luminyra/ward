package ward

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/seal"
	"github.com/luminyra/seal/box"
	"github.com/luminyra/seal/pass"
	"google.golang.org/grpc/metadata"
)

// VerifierConfig says whose requests a Verifier accepts. Its tags let
// github.com/luminyra/conf and TOML decoders fill it; nest it under
// env:"WARD" to read WARD_ISSUER, WARD_APPS and so on.
type VerifierConfig struct {
	// Issuer is ward's public URL, as its issuer setting says.
	Issuer string `toml:"issuer" json:"issuer" env:"ISSUER" required:"true" usage:"ward's public URL, the iss of access tokens"`
	// Apps are the IDs of the apps whose tokens are accepted, which the
	// tokens carry as their audience. A service that serves several apps
	// lists them all.
	Apps []string `toml:"apps" json:"apps" env:"APPS" required:"true" usage:"IDs of the apps whose access tokens are accepted"`
	// JWKSURL is where ward's keys are fetched. Empty selects
	// <Issuer>/.well-known/jwks.json; set it to reach ward at another
	// address than its public one, such as inside the cluster. A plain http
	// URL whose host is not a loopback address needs JWKS.AllowHTTP.
	JWKSURL string `toml:"jwks_url" json:"jwks_url" env:"JWKS_URL" usage:"where ward's keys are fetched; default <issuer>/.well-known/jwks.json"`
	// JWKS tunes the cache of ward's keys.
	JWKS seal.JWKSConfig `toml:"jwks" json:"jwks" env:"JWKS"`
	// Leeway allows clock skew. Zero selects 30 seconds.
	Leeway time.Duration `toml:"leeway" json:"leeway" env:"LEEWAY" default:"30s" usage:"allowed clock skew"`
	// GatewaySecrets are the secrets of a gateway in front, each base64
	// (standard or URL-safe, padded or not) of at least 32 bytes, with
	// whose decoded bytes it signs the Identity-* headers of
	// github.com/luminyra/seal/pass: the same string as quay's and pier's
	// auth.identity.secret. A request that carries them is then
	// taken as the gateway says. Several allow rotation. Empty accepts
	// access tokens alone.
	GatewaySecrets []string `toml:"gateway_secrets" json:"gateway_secrets" env:"GATEWAY_SECRETS" secret:"true" usage:"base64 secrets of a gateway that signs Identity-* headers; empty accepts tokens alone"`
}

// Verifier checks the requests of the users of one or more apps: their
// access tokens, with ward's public keys and without calling ward, or the
// identity headers a gateway in front signed. After it, FromContext says who
// is calling. It is safe for concurrent use.
type Verifier struct {
	tokens  *seal.Verifier
	gateway *pass.Verifier // nil without gateway secrets
	apps    []string
	// config is what tokens was made of, with the keys that it fetched.
	config seal.VerifierConfig
}

// NewVerifier returns a verifier of what cfg names. Only access tokens pass,
// by their typ at+jwt, signed with the keys at <issuer>/.well-known/jwks.json
// (or JWKSURL), which hold no key of ID tokens. The keys are fetched when
// first needed, cached, and fetched again as ward rotates them.
func NewVerifier(cfg VerifierConfig) (*Verifier, error) {
	if len(cfg.Apps) == 0 {
		return nil, errors.New("ward: Apps is required")
	}
	keysURL := cfg.JWKSURL
	if keysURL == "" {
		keysURL = strings.TrimSuffix(cfg.Issuer, "/") + "/.well-known/jwks.json"
	} else if u, err := url.Parse(keysURL); err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Host == "" {
		return nil, fmt.Errorf("ward: JWKSURL %q is not an http or https URL", keysURL)
	}
	config := seal.VerifierConfig{
		Issuer:   cfg.Issuer,
		Audience: slices.Clone(cfg.Apps),
		Leeway:   cfg.Leeway,
		Types:    []string{seal.AccessTokenType},
		Keys:     seal.JWKS(keysURL, cfg.JWKS),
	}
	tokens, err := seal.NewVerifier(config)
	if err != nil {
		return nil, err
	}
	v := &Verifier{tokens: tokens, apps: slices.Clone(cfg.Apps), config: config}
	if len(cfg.GatewaySecrets) > 0 {
		secrets := make([][]byte, len(cfg.GatewaySecrets))
		for i, s := range cfg.GatewaySecrets {
			if secrets[i], err = box.DecodeBase64(s); err != nil {
				return nil, fmt.Errorf("ward: gateway secret %d: %w", i+1, err)
			}
		}
		if v.gateway, err = pass.NewVerifier(pass.VerifierConfig{Secrets: secrets}); err != nil {
			return nil, fmt.Errorf("ward: %w", err)
		}
	}
	return v, nil
}

// ForApps returns a verifier like v of the users of other apps. The two share
// ward's keys, those that are cached already among them, so that it needs no
// answer of ward's that v does not need.
func (v *Verifier) ForApps(apps ...string) (*Verifier, error) {
	config := v.config
	config.Audience = slices.Clone(apps)
	tokens, err := seal.NewVerifier(config)
	if err != nil {
		return nil, err
	}
	return &Verifier{tokens: tokens, gateway: v.gateway, apps: config.Audience, config: config}, nil
}

// Verify returns who an access token is of. Errors match
// seal.ErrUnauthenticated, or seal.ErrKeysUnavailable when ward's keys could
// not be had.
func (v *Verifier) Verify(ctx context.Context, token string) (Identity, error) {
	claims, err := v.tokens.Verify(ctx, token)
	if err != nil {
		return Identity{}, err
	}
	return mapped(claims)
}

func mapped(claims *seal.Claims) (Identity, error) {
	id, err := IdentityOf(claims)
	if err != nil {
		return Identity{}, fmt.Errorf("%w: %w", seal.ErrUnauthenticated, err)
	}
	return id, nil
}

// Authenticate authenticates a gRPC call and returns a context carrying who
// it is of: by the identity a gateway signed in the call's incoming
// metadata, when the metadata carries a pass.HeaderSignature and the
// verifier has gateway secrets, and else by the Bearer authorization field.
// It fits mw.Authenticate of trans/rpc, so a service behind quay or pier
// needs no authenticator of its own. Users and machines pass alike;
// Identity.IsMachine tells them apart.
func (v *Verifier) Authenticate(ctx context.Context, authorization string) (context.Context, error) {
	if md, _ := metadata.FromIncomingContext(ctx); v.gateway != nil && len(md.Get(pass.HeaderSignature)) > 0 {
		id, err := v.ReadIdentity(MetadataCarrier(md))
		if err != nil {
			return ctx, err
		}
		return withGateway(ctx, id), nil
	}
	verified, err := v.tokens.Authenticate(ctx, authorization)
	if err != nil {
		return ctx, err
	}
	claims, _ := seal.FromContext(verified)
	id, err := mapped(claims)
	if err != nil {
		return ctx, err
	}
	return withIdentity(verified, id), nil
}

// AuthenticateRequest authenticates r: by the identity headers a gateway
// signed when it carries a pass.HeaderSignature and the verifier has
// gateway secrets, and else by its Bearer token. It implements
// seal.RequestAuthenticator.
func (v *Verifier) AuthenticateRequest(r *http.Request) (context.Context, error) {
	if v.gateway == nil || r.Header.Get(pass.HeaderSignature) == "" {
		verified, err := v.tokens.AuthenticateRequest(r)
		if err != nil {
			return r.Context(), err
		}
		claims, _ := seal.FromContext(verified)
		id, err := mapped(claims)
		if err != nil {
			return r.Context(), err
		}
		return withIdentity(verified, id), nil
	}
	id, err := v.ReadIdentity(pass.HeaderCarrier(r.Header))
	if err != nil {
		return r.Context(), err
	}
	return withGateway(r.Context(), id), nil
}

// withGateway returns ctx carrying an identity that a gateway signed, for
// FromContext, pass.FromContext and seal.FromContext.
func withGateway(ctx context.Context, id Identity) context.Context {
	p := id.Pass()
	return withIdentity(pass.WithIdentity(seal.WithClaims(ctx, p.Claims()), p), id)
}

// HTTP passes the requests that AuthenticateRequest accepts to next. It
// answers others 401 with a Bearer challenge, and 503 when ward's keys could
// not be had.
func (v *Verifier) HTTP(next http.Handler) http.Handler {
	return seal.Authenticated(v, "Bearer", next)
}

// ReadIdentity returns the identity that a gateway signed in the headers of
// c, such as pass.MapCarrier(msg.Headers) of a dove message. The identity
// must name a user of one of the verifier's apps. Errors match
// seal.ErrUnauthenticated; without gateway secrets, every call fails.
func (v *Verifier) ReadIdentity(c pass.Carrier) (Identity, error) {
	if v.gateway == nil {
		return Identity{}, fmt.Errorf("%w: no gateway secrets", seal.ErrUnauthenticated)
	}
	p, err := v.gateway.Read(c)
	if err != nil {
		return Identity{}, err
	}
	if p.Subject == "" {
		return Identity{}, fmt.Errorf("%w: identity without a subject", seal.ErrUnauthenticated)
	}
	if !slices.Contains(v.apps, p.App) {
		return Identity{}, fmt.Errorf("%w: identity of another app", seal.ErrUnauthenticated)
	}
	return IdentityFromPass(p), nil
}
