package ward

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/luminyra/seal"
	"github.com/luminyra/seal/pass"
)

// VerifierConfig says whose requests a Verifier accepts. Its tags let
// github.com/luminyra/conf and YAML decoders fill it; nest it under
// env:"WARD" to read WARD_ISSUER, WARD_APPS and so on.
type VerifierConfig struct {
	// Issuer is ward's public URL, as its issuer setting says.
	Issuer string `yaml:"issuer" json:"issuer" env:"ISSUER" required:"true" usage:"ward's public URL, the iss of access tokens"`
	// Apps are the IDs of the apps whose tokens are accepted, which the
	// tokens carry as their audience. A service that serves several apps
	// lists them all.
	Apps []string `yaml:"apps" json:"apps" env:"APPS" required:"true" usage:"IDs of the apps whose access tokens are accepted"`
	// JWKSURL is where ward's keys are fetched. Empty selects
	// <Issuer>/.well-known/jwks.json; set it to reach ward at another
	// address than its public one, such as inside the cluster. A plain http
	// URL whose host is not a loopback address needs JWKS.AllowHTTP.
	JWKSURL string `yaml:"jwks_url" json:"jwks_url" env:"JWKS_URL" usage:"where ward's keys are fetched; default <issuer>/.well-known/jwks.json"`
	// JWKS tunes the cache of ward's keys.
	JWKS seal.JWKSConfig `yaml:"jwks" json:"jwks" env:"JWKS"`
	// Leeway allows clock skew. Zero selects 30 seconds.
	Leeway time.Duration `yaml:"leeway" json:"leeway" env:"LEEWAY" default:"30s" usage:"allowed clock skew"`
	// GatewaySecrets are the secrets of a gateway in front, each base64
	// (standard or URL-safe, padded or not) of at least 32 bytes, with
	// whose decoded bytes it signs the Identity-* headers of
	// github.com/luminyra/seal/pass: the same string as quay's and pier's
	// auth.identity.secret. A request that carries them is then
	// taken as the gateway says. Several allow rotation. Empty accepts
	// access tokens alone.
	GatewaySecrets []string `yaml:"gateway_secrets" json:"gateway_secrets" env:"GATEWAY_SECRETS" secret:"true" usage:"base64 secrets of a gateway that signs Identity-* headers; empty accepts tokens alone"`
}

// Verifier checks the requests of the users of one or more apps: their
// access tokens, with ward's public keys and without calling ward, or the
// identity headers a gateway in front signed. After it, FromContext says who
// is calling. It is safe for concurrent use.
type Verifier struct {
	tokens  *seal.Verifier
	gateway *pass.Verifier // nil without gateway secrets
	apps    []string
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
	tokens, err := seal.NewVerifier(seal.VerifierConfig{
		Issuer:   cfg.Issuer,
		Audience: slices.Clone(cfg.Apps),
		Leeway:   cfg.Leeway,
		Types:    []string{seal.AccessTokenType},
		Keys:     seal.JWKS(keysURL, cfg.JWKS),
	})
	if err != nil {
		return nil, err
	}
	v := &Verifier{tokens: tokens, apps: slices.Clone(cfg.Apps)}
	if len(cfg.GatewaySecrets) > 0 {
		secrets := make([][]byte, len(cfg.GatewaySecrets))
		for i, s := range cfg.GatewaySecrets {
			if secrets[i], err = decodeSecret(s); err != nil {
				return nil, fmt.Errorf("ward: gateway secret %d: %w", i+1, err)
			}
		}
		if v.gateway, err = pass.NewVerifier(pass.VerifierConfig{Secrets: secrets}); err != nil {
			return nil, fmt.Errorf("ward: %w", err)
		}
	}
	return v, nil
}

// decodeSecret decodes base64, standard or URL-safe, padded or not.
func decodeSecret(s string) ([]byte, error) {
	s = strings.TrimSpace(s)
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(s); err == nil {
			return b, nil
		}
	}
	return nil, errors.New("not base64")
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

// Authenticate verifies a Bearer authorization field and returns a context
// carrying who it is of. It fits mw.Authenticate of trans/rpc.
func (v *Verifier) Authenticate(ctx context.Context, authorization string) (context.Context, error) {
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
	p := id.Pass()
	ctx := pass.WithIdentity(seal.WithClaims(r.Context(), p.Claims()), p)
	return withIdentity(ctx, id), nil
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
