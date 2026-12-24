// Package openid signs users in with other OpenID Providers, such as Google
// and Apple, by the authorization code flow with PKCE.
package openid

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/luminyra/conc"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/application/federation"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/pkg/clock"
)

const (
	// metadataTTL is how long a discovery document is reused, and retryAfter
	// how long one stays in use after fetching the next failed.
	metadataTTL = time.Hour
	retryAfter  = time.Minute
	// maxBody bounds what ward reads of a provider's answer.
	maxBody = 1 << 20
	// secretLifetime is that of a signed client secret, used at once.
	secretLifetime = 5 * time.Minute
	// maxSubject is what OpenID Connect allows a sub to have.
	maxSubject = 255
)

// Client implements federation.Upstream.
type Client struct {
	http  *http.Client
	clock clock.Clock

	mu        sync.Mutex
	providers map[string]*provider
	discovery conc.Singleflight[string, *provider]
}

// provider is what ward knows of an issuer.
type provider struct {
	metadata  metadata
	keys      seal.KeySource
	fetchedAt time.Time
}

type metadata struct {
	Issuer        string   `json:"issuer"`
	Authorization string   `json:"authorization_endpoint"`
	Token         string   `json:"token_endpoint"`
	JWKS          string   `json:"jwks_uri"`
	Scopes        []string `json:"scopes_supported"`
	AuthMethods   []string `json:"token_endpoint_auth_methods_supported"`
	Prompts       []string `json:"prompt_values_supported"`
}

// New makes a client of providers.
func New(clk clock.Clock) *Client {
	return &Client{
		// The endpoints answer at once or not at all, and a redirect would
		// take the client's secret somewhere else.
		http: &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		}},
		clock: clk, providers: map[string]*provider{},
	}
}

// URL is where the browser signs in at the provider.
func (c *Client) URL(ctx context.Context, p app.Provider, r federation.Request) (string, error) {
	known, err := c.discover(ctx, p.Issuer)
	if err != nil {
		return "", err
	}
	location, err := url.Parse(known.metadata.Authorization)
	if err != nil {
		return "", fmt.Errorf("%w: %w", federation.ErrUnavailable, err)
	}
	scopes := scopes(known.metadata)
	challenge := sha256.Sum256([]byte(r.Verifier))
	q := location.Query()
	for name, value := range map[string]string{
		"response_type": "code", "client_id": p.ClientID, "redirect_uri": r.RedirectURI, "scope": strings.Join(scopes, " "),
		"state": r.State, "nonce": r.Nonce,
		"code_challenge": base64.RawURLEncoding.EncodeToString(challenge[:]), "code_challenge_method": "S256",
	} {
		q.Set(name, value)
	}
	// Apple has a name scope of its own, sends what it asks for only in a form
	// post, and takes no prompt.
	if slices.Contains(scopes, "name") {
		q.Set("response_mode", "form_post")
	} else if prompt := prompt(known.metadata, r.Fresh); prompt != "" {
		q.Set("prompt", prompt)
	}
	location.RawQuery = q.Encode()
	return location.String(), nil
}

// scopes asks for whom the provider can tell of.
func scopes(m metadata) []string {
	if len(m.Scopes) == 0 {
		return []string{"openid", "email", "profile"}
	}
	asked := []string{"openid"}
	for _, scope := range []string{"email", "profile", "name"} {
		if slices.Contains(m.Scopes, scope) {
			asked = append(asked, scope)
		}
	}
	return asked
}

// prompt has the provider ask which of its accounts to use, rather than go by
// whoever the browser is signed in as, and for a sign-in again when one is
// wanted and the provider says it can ask for it.
func prompt(m metadata, fresh bool) string {
	switch {
	case fresh && slices.Contains(m.Prompts, "login"):
		return "login"
	case len(m.Prompts) == 0 || slices.Contains(m.Prompts, "select_account"):
		return "select_account"
	default:
		return ""
	}
}

// discover returns what the issuer's discovery document says, fetching it
// once an hour.
func (c *Client) discover(ctx context.Context, issuer string) (*provider, error) {
	if known, fresh := c.cached(issuer); fresh {
		return known, nil
	}
	return c.discovery.Do(ctx, issuer, func(ctx context.Context) (*provider, error) {
		// A previous request may have completed between the lookup and Do.
		known, fresh := c.cached(issuer)
		if fresh {
			return known, nil
		}
		fetched, err := c.fetch(ctx, issuer)
		if err != nil {
			if known == nil {
				return nil, fmt.Errorf("%w: %w", federation.ErrUnavailable, err)
			}
			// The last one is better than none while the provider is away.
			kept := *known
			kept.fetchedAt = c.clock.Now().Add(retryAfter - metadataTTL)
			fetched = &kept
		}
		c.mu.Lock()
		defer c.mu.Unlock()
		c.providers[issuer] = fetched
		return fetched, nil
	})
}

func (c *Client) cached(issuer string) (*provider, bool) {
	c.mu.Lock()
	known := c.providers[issuer]
	c.mu.Unlock()
	return known, known != nil && c.clock.Now().Sub(known.fetchedAt) < metadataTTL
}

func (c *Client) fetch(ctx context.Context, issuer string) (*provider, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(issuer, "/")+"/.well-known/openid-configuration", nil)
	if err != nil {
		return nil, err
	}
	var m metadata
	if status, err := c.do(req, &m); err != nil || status != http.StatusOK {
		return nil, cmp.Or(err, fmt.Errorf("discovery answered %d", status))
	}
	if m.Issuer != issuer {
		return nil, fmt.Errorf("discovery is of issuer %q, not %q", m.Issuer, issuer)
	}
	for _, endpoint := range []string{m.Authorization, m.Token, m.JWKS} {
		if !app.IsEndpointURL(endpoint) {
			return nil, fmt.Errorf("discovery names the endpoint %q", endpoint)
		}
	}
	// IsEndpointURL has let http through only on a private network.
	keys := seal.JWKS(m.JWKS, seal.JWKSConfig{AllowHTTP: true, Client: c.http, Now: c.clock.Now})
	return &provider{metadata: m, keys: keys, fetchedAt: c.clock.Now()}, nil
}

// do sends the request and decodes a JSON answer into out.
func (c *Client) do(req *http.Request, out any) (int, error) {
	req.Header.Set("Accept", "application/json")
	resp, err := c.http.Do(req)
	if err != nil {
		return 0, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxBody))
	if err != nil {
		return 0, err
	}
	if err := json.Unmarshal(body, out); err != nil {
		return resp.StatusCode, fmt.Errorf("answer of status %d is not JSON: %w", resp.StatusCode, err)
	}
	return resp.StatusCode, nil
}

// Exchange trades the code for an ID token and returns whom it names.
func (c *Client) Exchange(ctx context.Context, p app.Provider, r federation.Request, a federation.Answer) (identity.External, error) {
	known, err := c.discover(ctx, p.Issuer)
	if err != nil {
		return identity.External{}, err
	}
	token, err := c.idToken(ctx, known.metadata, p, r, a.Code)
	if err != nil {
		return identity.External{}, err
	}
	verifier, err := seal.NewVerifier(seal.VerifierConfig{
		Issuer: p.Issuer, Audience: []string{p.ClientID}, Keys: known.keys, Now: c.clock.Now,
	})
	if err != nil {
		return identity.External{}, err
	}
	claims, err := verifier.Verify(ctx, token)
	switch {
	case errors.Is(err, seal.ErrKeysUnavailable):
		return identity.External{}, fmt.Errorf("%w: %w", federation.ErrUnavailable, err)
	case err != nil:
		return identity.External{}, fmt.Errorf("%w: %w", federation.ErrRefused, err)
	}
	var said struct {
		nonce, party, email, name, picture string
	}
	for claim, into := range map[string]*string{
		"nonce": &said.nonce, "azp": &said.party, "email": &said.email, "name": &said.name, "picture": &said.picture,
	} {
		if raw, ok := claims.Raw[claim]; ok {
			_ = json.Unmarshal(raw, into) // one of another type is as none
		}
	}
	switch {
	case said.nonce != r.Nonce:
		return identity.External{}, fmt.Errorf("%w: the ID token answers another request", federation.ErrRefused)
	case said.party != "" && said.party != p.ClientID:
		return identity.External{}, fmt.Errorf("%w: the ID token is for another client", federation.ErrRefused)
	case len(claims.Subject) > maxSubject:
		return identity.External{}, fmt.Errorf("%w: the subject is too long", federation.ErrRefused)
	}
	// Apple says "true" as a string.
	verified := string(claims.Raw["email_verified"])
	return identity.External{
		Provider: p.ID, Issuer: p.Issuer, Subject: claims.Subject,
		Email: said.email, EmailVerified: verified == "true" || verified == `"true"`,
		Name: cmp.Or(said.name, appleName(a.User)), Picture: said.picture,
	}, nil
}

// idToken redeems the code at the token endpoint.
func (c *Client) idToken(ctx context.Context, m metadata, p app.Provider, r federation.Request, code string) (string, error) {
	secret := p.ClientSecret
	if p.PrivateKey != "" {
		var err error
		if secret, err = c.signedSecret(ctx, p); err != nil {
			return "", err
		}
	}
	form := url.Values{
		"grant_type": {"authorization_code"}, "code": {code}, "redirect_uri": {r.RedirectURI}, "code_verifier": {r.Verifier},
		"client_id": {p.ClientID},
	}
	// Basic authentication is what a provider takes when it does not say.
	inBody := slices.Contains(m.AuthMethods, "client_secret_post")
	if inBody {
		form.Set("client_secret", secret)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.Token, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if !inBody {
		req.SetBasicAuth(url.QueryEscape(p.ClientID), url.QueryEscape(secret))
	}
	var answer struct {
		IDToken string `json:"id_token"`
		Error   string `json:"error"`
	}
	status, err := c.do(req, &answer)
	switch {
	case status == 0:
		return "", fmt.Errorf("%w: %w", federation.ErrUnavailable, err)
	case status >= http.StatusInternalServerError:
		return "", fmt.Errorf("%w: the token endpoint answered %d", federation.ErrUnavailable, status)
	case err != nil || status != http.StatusOK || answer.IDToken == "":
		return "", fmt.Errorf("%w: the token endpoint answered %d %q", federation.ErrRefused, status, answer.Error)
	}
	return answer.IDToken, nil
}

// signedSecret is the client secret of a provider that takes a JWT signed
// with the client's key, as Sign in with Apple does.
func (c *Client) signedSecret(ctx context.Context, p app.Provider) (string, error) {
	key, err := app.ParseSigningKey(p.PrivateKey)
	if err != nil {
		return "", err
	}
	ring, err := seal.NewKeyRing(seal.SigningKey{ID: p.KeyID, Algorithm: "ES256", Signer: key})
	if err != nil {
		return "", err
	}
	signer, err := seal.NewSigner(seal.SignerConfig{Issuer: p.TeamID, Keys: ring, TTL: secretLifetime, Now: c.clock.Now})
	if err != nil {
		return "", err
	}
	return signer.Sign(ctx, seal.Token{Subject: p.ClientID, Audience: []string{p.Issuer}})
}

// appleName reads the name from the user field that Apple posts.
func appleName(user string) string {
	var said struct {
		Name struct {
			First string `json:"firstName"`
			Last  string `json:"lastName"`
		} `json:"name"`
	}
	if json.Unmarshal([]byte(user), &said) != nil {
		return ""
	}
	return strings.TrimSpace(said.Name.First + " " + said.Name.Last)
}
