// Package oidc makes ward an OpenID Provider: the OAuth 2.1 authorization
// code flow with PKCE, the login page where a browser signs on once for the
// apps of a pool, and the pages around it to sign up, reset a password and
// confirm an address.
package oidc

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/glot"
	"github.com/luminyra/ward/internal/application/access"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/application/federation"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/oauth"
	"github.com/luminyra/ward/internal/domain/passkey"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/internal/port/rpc"
	"github.com/luminyra/ward/pkg/clock"
)

// The paths of the provider's endpoints, below the issuer.
const (
	discoveryPath = "/.well-known/openid-configuration"
	metadataPath  = "/.well-known/oauth-authorization-server"
	jwksPath      = "/oauth2/jwks.json"
	authorizePath = "/oauth2/authorize"
	tokenPath     = "/oauth2/token"
	userInfoPath  = "/oauth2/userinfo"
	revokePath    = "/oauth2/revoke"
	logoutPath    = "/oauth2/logout"
	loginPath     = "/oauth2/login"
	signUpPath    = "/oauth2/signup"
	picturePath   = "/oauth2/picture.webp"
	lookPath      = "/oauth2/look"
	forgotPath    = "/oauth2/forgot-password"
	resetPath     = "/oauth2/reset-password"
	verifyPath    = "/oauth2/verify-email"
	confirmPath   = "/oauth2/confirm-email"
	callbackPath  = "/oauth2/callback"
	registerPath  = "/oauth2/register"
	consentPath   = "/oauth2/consent"
)

// maxForm bounds the body of a form post.
const maxForm = 64 << 10

// Apps finds the apps that are the provider's clients; apps.Directory
// implements it.
type Apps interface {
	rpc.Directory
	// CachedApp never loads a missing app.
	CachedApp(id uuid.UUID) (*app.App, bool)
	OriginAllowed(ctx context.Context, appID uuid.UUID, origin string) (bool, error)
}

// SignIns are the use cases of signing in; see sessions.Service.
type SignIns interface {
	Login(ctx context.Context, c sessions.Credentials) (sessions.Tokens, error)
	SendCode(ctx context.Context, appID uuid.UUID, identifier string) (codes.Sent, error)
	SignInWithCode(ctx context.Context, c sessions.CodeCredentials) (sessions.Tokens, error)
	VerifyFactor(ctx context.Context, c sessions.FactorCredentials) (sessions.Tokens, error)
	BeginPasskey(ctx context.Context, appID uuid.UUID) (passkey.Request, error)
	SignInWithPasskey(ctx context.Context, c sessions.PasskeyCredentials) (sessions.Tokens, error)
	SignOn(ctx context.Context, a *app.App, token string) (*session.Session, error)
	FindSignOn(ctx context.Context, a *app.App, token string) (*session.Session, error)
	ReplaceSignOn(ctx context.Context, a *app.App, previous, token string) (*session.Session, error)
	SignOut(ctx context.Context, a *app.App, token string) error
	SignOutOf(ctx context.Context, userID, sessionID uuid.UUID) error
	Authorize(ctx context.Context, signOn *session.Session, a sessions.Authorization) (string, error)
	Exchange(ctx context.Context, c sessions.CodeExchange) (sessions.Granted, error)
	Refresh(ctx context.Context, appID uuid.UUID, refreshToken string, options ...sessions.RefreshOption) (sessions.Tokens, error)
	Logout(ctx context.Context, appID uuid.UUID, refreshToken string) error
	LogoutClient(ctx context.Context, clientID uuid.UUID, refreshToken string) error
	UserOf(ctx context.Context, accessToken string, check func(uuid.UUID) error) (*user.User, uuid.UUID, error)
	SignInWithIdentity(ctx context.Context, c sessions.IdentityCredentials) (sessions.Tokens, error)
	SignUpWithIdentity(ctx context.Context, c sessions.IdentityCredentials) (sessions.Tokens, error)
}

// Federation runs the sign-ins with other providers; see federation.Service.
type Federation interface {
	Begin(ctx context.Context, start federation.Start) (location, token string, err error)
	Return(ctx context.Context, token string) (*identity.Flow, error)
	Identify(ctx context.Context, f *identity.Flow, token string, a federation.Answer) (identity.External, error)
	Hold(ctx context.Context, f *identity.Flow, e identity.External) (string, error)
	Held(ctx context.Context, token string) (*identity.Flow, error)
	Release(ctx context.Context, token string) (*identity.Flow, error)
}

// Accounts are the use cases of the account pages; see accounts.Service.
type Accounts interface {
	Register(ctx context.Context, r accounts.Registration) error
	RequestPasswordReset(ctx context.Context, appID uuid.UUID, email string) error
	ResetPassword(ctx context.Context, r accounts.PasswordReset) error
	VerifyEmail(ctx context.Context, v accounts.EmailVerification) error
	ResendVerificationEmail(ctx context.Context, appID uuid.UUID, email string) error
	ConfirmEmailChange(ctx context.Context, l accounts.MailedLink) error
	LinkIdentity(ctx context.Context, appID, userID uuid.UUID, e identity.External) error
	Handle(ctx context.Context, userID uuid.UUID) (string, error)
}

// Memberships tells which organizations a user is in; see access.Service.
type Memberships interface {
	Of(ctx context.Context, appID, userID uuid.UUID) (access.Access, error)
}

// Hints reads the ID tokens apps send back to say whom they mean.
type Hints interface {
	// Hint fails with session.ErrInvalidAccessToken for a token that is not
	// an ID token of ward's, or that expired more than lifetime ago.
	Hint(ctx context.Context, token string, lifetime time.Duration) (session.Identity, error)
	// LogoutHint returns only the verified app for expired tokens.
	LogoutHint(ctx context.Context, token string) (session.Identity, error)
}

// Config is what a Provider is made of. Every field is required,
// but for those that say what leaving them empty does.
type Config struct {
	// Issuer is ward's public URL.
	Issuer   string
	Apps     Apps
	Icons    Icons
	SignIns  SignIns
	Accounts Accounts
	// Federation signs users in with the providers of apps.
	Federation Federation
	Hints      Hints
	// PublicKeys is the JWK Set of every key ward signs with.
	PublicKeys []byte
	// Lifetime is how long sessions last at most.
	Lifetime time.Duration
	Messages *glot.Bundle
	// Clients limits the requests of one address.
	Clients rpc.Limiter
	// LookDomain is the domain in whose cookies ward's pages and the consoles
	// share the language and the scheme; empty keeps ward's to itself.
	LookDomain string
	// Services issues service tokens; nil issues none.
	Services ServiceTokens
	// Machines issues machines' tokens; nil issues none.
	Machines MachineTokens
	// Registrations registers clients that ask for the Resources, such as MCP
	// clients; without either, none may register or sign anyone in.
	Registrations Registrations
	Resources     oauth.Resources
	// Memberships are what a user picks from when allowing such a client.
	Memberships Memberships
	Clock       clock.Clock
	Logger      *slog.Logger
}

// Provider serves the endpoints of an OpenID Provider.
type Provider struct {
	Config
	// issuer has no trailing slash, and origin is its scheme and host.
	issuer, origin string
}

// New makes a provider.
func New(c Config) (*Provider, error) {
	origin, err := Origin(c.Issuer)
	if err != nil {
		return nil, err
	}
	return &Provider{Config: c, issuer: strings.TrimSuffix(c.Issuer, "/"), origin: origin}, nil
}

// TokenURL is ward's token endpoint, which machines may name as the
// audience of their assertions.
func TokenURL(issuer string) string { return strings.TrimSuffix(issuer, "/") + tokenPath }

// RedirectURI is where providers send browsers back to, which is what an
// operator registers at each of them.
func RedirectURI(issuer string) string { return strings.TrimSuffix(issuer, "/") + callbackPath }

// Origin returns the origin of ward's public URL as browsers write it, which
// is where its login page is.
func Origin(issuer string) (string, error) {
	u, err := url.Parse(issuer)
	if err != nil {
		return "", err
	}
	origin := strings.ToLower(u.Scheme + "://" + u.Host)
	if parsed, err := app.ParseOrigin(origin); err == nil {
		origin = string(parsed)
	}
	return origin, nil
}

// Handlers returns the routes of the provider.
func (p *Provider) Handlers() map[string]http.Handler {
	// What browsers and anyone ask counts against their address. An app's
	// calls are counted once it is known who makes them.
	browsers := map[string]http.HandlerFunc{
		"GET " + discoveryPath:  p.discovery,
		"GET " + jwksPath:       p.jwks,
		"GET " + authorizePath:  p.authorize,
		"POST " + authorizePath: p.authorize,
		"GET " + loginPath:      p.loginPage,
		"POST " + loginPath:     p.login,
		"GET " + logoutPath:     p.logout,
		"POST " + logoutPath:    p.logout,
		"GET " + signUpPath:     p.signUpPage,
		"POST " + signUpPath:    p.signUp,
		"POST " + lookPath:      p.look,
		"GET " + forgotPath:     p.forgotPage,
		"POST " + forgotPath:    p.forgot,
		"GET " + resetPath:      p.linked(resetPath, resetView),
		"POST " + resetPath:     p.reset,
		"GET " + verifyPath:     p.linked(verifyPath, verifyView),
		"POST " + verifyPath:    p.verify,
		"GET " + confirmPath:    p.linked(confirmPath, confirmView),
		"POST " + confirmPath:   p.confirmEmail,
		"GET " + callbackPath:   p.callback,
		"POST " + callbackPath:  p.postedBack,
		"GET " + appsPath:       p.profiles,
	}
	apps := map[string]http.HandlerFunc{
		"POST " + tokenPath:    p.token,
		"GET " + userInfoPath:  p.userInfo,
		"POST " + userInfoPath: p.userInfo,
		"POST " + revokePath:   p.revoke,
	}
	for _, path := range []string{tokenPath, userInfoPath, revokePath} {
		apps["OPTIONS "+path] = p.preflight
	}
	if p.registers() {
		for _, path := range p.metadataPaths() {
			browsers["GET "+path] = p.discovery
		}
		browsers["POST "+registerPath] = p.register
		browsers["POST "+consentPath] = p.consent
	}
	handlers := make(map[string]http.Handler, len(browsers)+len(apps))
	for pattern, serve := range browsers {
		handlers[pattern] = p.withClient(p.limited(serve))
	}
	// Not counted: a page and its picture would take two of an address's calls.
	handlers["GET "+picturePath] = http.HandlerFunc(p.picturePage)
	// Not counted either, unless there is no such icon.
	handlers["GET "+iconPath] = p.withClient(p.icon)
	for pattern, serve := range apps {
		handlers[pattern] = p.withClient(serve)
	}
	return handlers
}

// withClient gives each request its client's context.
func (p *Provider) withClient(serve http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		r = p.withLook(r, r.URL.Query())
		serve(w, r.WithContext(rpc.WithRequest(r, p.Messages))) //nolint:contextcheck // It derives from r's.
	})
}

// limited counts each request against its client's limit.
func (p *Provider) limited(serve http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !rpc.Allowed(r.Context(), p.Clients) {
			tooMany(w)
			return
		}
		serve(w, r)
	}
}

// tooMany answers a request over its limit.
func tooMany(w http.ResponseWriter) {
	w.Header().Set("Retry-After", "60")
	writeOAuthError(w, http.StatusTooManyRequests, "temporarily_unavailable", "Too many requests. Try again later.")
}

// discovery is the metadata of OpenID Connect Discovery and RFC 8414, the same at
// both addresses.
func (p *Provider) discovery(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=300")
	doc := map[string]any{
		"issuer":                                     p.Issuer,
		"authorization_endpoint":                     p.issuer + authorizePath,
		"token_endpoint":                             p.issuer + tokenPath,
		"userinfo_endpoint":                          p.issuer + userInfoPath,
		"revocation_endpoint":                        p.issuer + revokePath,
		"end_session_endpoint":                       p.issuer + logoutPath,
		"jwks_uri":                                   p.issuer + jwksPath,
		"response_types_supported":                   []string{"code"},
		"response_modes_supported":                   []string{"query"},
		"grant_types_supported":                      p.grantTypes(),
		"subject_types_supported":                    []string{"public"},
		"id_token_signing_alg_values_supported":      []string{"ES256"},
		"scopes_supported":                           oauth.Scopes,
		"token_endpoint_auth_methods_supported":      p.tokenAuthMethods(),
		"revocation_endpoint_auth_methods_supported": []string{"none", "client_secret_basic", "client_secret_post"},
		"code_challenge_methods_supported":           []string{"S256"},
		"claims_supported": []string{
			"roles",
			"sub", "iss", "aud", "exp", "iat", "auth_time", "nonce", "sid", "email", "email_verified", "preferred_username", "name", "picture",
			"phone_number", "phone_number_verified",
		},
		"authorization_response_iss_parameter_supported": true,
		"request_uri_parameter_supported":                false,
		"ui_locales_supported":                           p.Messages.Languages(),
	}
	if p.Machines != nil {
		doc["token_endpoint_auth_signing_alg_values_supported"] = []string{"ES256", "EdDSA", "RS256"}
	}
	if p.registers() {
		doc["registration_endpoint"] = p.issuer + registerPath
	}
	writeJSON(w, http.StatusOK, doc)
}

// jwks publishes the keys that an OpenID Connect client verifies with.
func (p *Provider) jwks(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Cache-Control", "public, max-age=300")
	w.Header().Set("Content-Type", "application/jwk-set+json")
	_, _ = w.Write(p.PublicKeys)
}

// client returns the app of the ID, or nil for one that is no app's.
func (p *Provider) client(ctx context.Context, id string) (*app.App, error) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return nil, nil //nolint:nilnil,nilerr // an ID that is none names no app
	}
	a, err := p.Apps.App(ctx, parsed)
	if isNotFound(err) {
		return nil, nil //nolint:nilnil // as is an unknown one
	}
	return a, err
}

func isNotFound(err error) bool { return errors.Is(err, app.ErrNotFound) }

// preflight answers for a page that any app allows; the request that follows
// is checked against the app it is for.
func (p *Provider) preflight(w http.ResponseWriter, r *http.Request) {
	if !p.allowOrigin(w, r, uuid.UUID{}) {
		return
	}
	w.Header().Set("Access-Control-Allow-Methods", "GET, POST")
	w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type")
	w.Header().Set("Access-Control-Max-Age", "600")
	w.WriteHeader(http.StatusNoContent)
}

// allowOrigin admits a request without an Origin, or with one that the app,
// or any app for the zero ID, allows; otherwise it answers 403. Cookies play
// no part in these endpoints, so no credentials are allowed.
func (p *Provider) allowOrigin(w http.ResponseWriter, r *http.Request, appID uuid.UUID) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	w.Header().Add("Vary", "Origin")
	ok, err := p.Apps.OriginAllowed(r.Context(), appID, origin)
	if err != nil {
		p.fail(w, r, err)
		return false
	}
	if !ok {
		if r.Method != http.MethodOptions && rpc.CheckOrigin(p.Clients, r.RemoteAddr) != nil {
			tooMany(w)
			return false
		}
		writeOAuthError(w, http.StatusForbidden, "invalid_request", "Origin not allowed.")
		return false
	}
	w.Header().Set("Access-Control-Allow-Origin", origin)
	return true
}

// fail logs an unexpected failure and answers 500.
func (p *Provider) fail(w http.ResponseWriter, r *http.Request, err error) {
	p.Logger.ErrorContext(r.Context(), "request failed", slog.String("path", r.URL.Path), slog.Any("error", err))
	writeOAuthError(w, http.StatusInternalServerError, "server_error", "Something went wrong.")
}

// sameOrigin reports whether a form post came from ward's own pages: a
// browser says where every post comes from.
func (p *Provider) sameOrigin(r *http.Request) bool { return r.Header.Get("Origin") == p.origin }

func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body) //nolint:errchkjson // The bodies are maps of plain values.
}

// writeOAuthError answers as RFC 6749 section 5.2 describes.
func writeOAuthError(w http.ResponseWriter, status int, code, description string) {
	writeJSON(w, status, map[string]string{"error": code, "error_description": description})
}

// bearer returns the bearer token of the request, or "".
func bearer(r *http.Request) string {
	scheme, token, ok := strings.Cut(r.Header.Get("Authorization"), " ")
	if !ok || !strings.EqualFold(scheme, "bearer") {
		return ""
	}
	return token
}

// parseForm reads a form post, bounded.
func parseForm(w http.ResponseWriter, r *http.Request) error {
	r.Body = http.MaxBytesReader(w, r.Body, maxForm)
	return r.ParseForm()
}

// single reports whether no parameter is given more than once, which OAuth
// forbids.
func single(values url.Values) bool {
	for _, v := range values {
		if len(v) > 1 {
			return false
		}
	}
	return true
}

// grantTypes are the grants the token endpoint answers.
func (p *Provider) grantTypes() []string {
	if p.services() || p.Machines != nil {
		return []string{"authorization_code", "refresh_token", "client_credentials"}
	}
	return []string{"authorization_code", "refresh_token"}
}

// tokenAuthMethods are the ways a client authenticates at the token
// endpoint: machines by private_key_jwt.
func (p *Provider) tokenAuthMethods() []string {
	methods := []string{"none", "client_secret_basic", "client_secret_post"}
	if p.Machines != nil {
		methods = append(methods, "private_key_jwt")
	}
	return methods
}

func (p *Provider) services() bool { return p.Services != nil && p.Services.Supported() }
