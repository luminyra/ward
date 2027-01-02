package oidc

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"mime"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"uuid"

	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/oauth"
	"github.com/luminyra/ward/internal/domain/org"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/port/rpc"
)

// Registrations are the use cases of the clients that register themselves, such
// as MCP clients; see clients.Service.
type Registrations interface {
	Register(ctx context.Context, name string, redirectURIs []string) (*oauth.Client, error)
	Find(ctx context.Context, clientID string) (*oauth.Client, error)
	AllowsRedirect(c *oauth.Client, uri string) bool
	Use(ctx context.Context, id uuid.UUID) error
}

// registers reports whether clients may register themselves: only with a
// resource for them to ask for.
func (p *Provider) registers() bool { return p.Registrations != nil && len(p.Resources) > 0 }

// isRegistered reports whether the client_id is that of a registered client
// rather than an app's.
func (p *Provider) isRegistered(clientID string) bool {
	return p.registers() && strings.HasPrefix(clientID, oauth.ClientPrefix)
}

// metadataPaths are where RFC 8414 has the metadata: for an issuer with a path,
// that path comes after the well-known one, at the root of the host. ward
// answers at its own root too, which a proxy may strip the path for.
func (p *Provider) metadataPaths() []string {
	paths := []string{metadataPath}
	if u, err := url.Parse(p.issuer); err == nil && u.Path != "" {
		paths = append(paths, metadataPath+u.EscapedPath())
	}
	return paths
}

// register registers a client, as RFC 7591 describes, without a token. Every
// client is public: it gets no secret, whatever it asks for. Requests are JSON,
// which another site's page cannot post.
func (p *Provider) register(w http.ResponseWriter, r *http.Request) {
	refuse := func(code, description string) { writeOAuthError(w, http.StatusBadRequest, code, description) }
	var asked struct {
		Name          string   `json:"client_name"`
		RedirectURIs  []string `json:"redirect_uris"`
		GrantTypes    []string `json:"grant_types"`
		ResponseTypes []string `json:"response_types"`
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" || json.NewDecoder(http.MaxBytesReader(w, r.Body, maxForm)).Decode(&asked) != nil {
		refuse("invalid_client_metadata", "The body must be a JSON object of client metadata.")
		return
	}
	if len(asked.GrantTypes) > 0 && !slices.Contains(asked.GrantTypes, "authorization_code") ||
		len(asked.ResponseTypes) > 0 && !slices.Contains(asked.ResponseTypes, "code") {
		refuse("invalid_client_metadata", "Clients use the authorization_code grant and the code response type.")
		return
	}
	c, err := p.Registrations.Register(r.Context(), asked.Name, asked.RedirectURIs)
	switch {
	case rpc.IsRateLimited(err):
		tooMany(w)
	case errors.Is(err, oauth.ErrInvalidRedirect):
		refuse("invalid_redirect_uri", "redirect_uris must have an http URL on a loopback address, or an https one that this server's operator allows.")
	case err != nil:
		p.fail(w, r, err)
	default:
		// What ward does not keep is left out, and what it changed is as kept.
		writeJSON(w, http.StatusCreated, map[string]any{
			"client_id": c.PublicID(), "client_id_issued_at": c.CreatedAt.Unix(), "client_name": c.Name, "redirect_uris": c.RedirectURIs,
			"grant_types": []string{"authorization_code", "refresh_token"}, "response_types": []string{"code"},
			"token_endpoint_auth_method": "none",
		})
	}
}

// parseRegistered reads the authorization request of a registered client, as
// parse does an app's, whose user it signs in: that of the resource it asks for
// (RFC 8707).
func (p *Provider) parseRegistered(ctx context.Context, q url.Values) (*request, *refusal, error) {
	c, err := p.Registrations.Find(ctx, q.Get("client_id"))
	if errors.Is(err, oauth.ErrUnknownClient) {
		return nil, nil, nil
	}
	if err != nil {
		return nil, nil, err
	}
	if !single(q) || !p.Registrations.AllowsRedirect(c, q.Get("redirect_uri")) {
		return nil, nil, nil
	}
	// What an app may ask for its own user is not a stranger's to ask: connecting
	// a provider, leaving for one, and naming the user by an ID token.
	q = q.Clone()
	for _, name := range []string{"link", "provider", "id_token_hint"} {
		q.Del(name)
	}
	r := newRequest(nil, q)
	r.client = c
	// An ID token says that an app signed the user in, and may sign them out of
	// ward without asking: a client gets none.
	r.scopes = slices.DeleteFunc(r.scopes, func(s string) bool { return s == oauth.ScopeOpenID })
	resource, ok := oauth.CanonicalResource(q.Get("resource"))
	if !ok {
		return p.check(ctx, r)
	}
	id, ok := p.Resources[resource]
	if !ok {
		return p.check(ctx, r)
	}
	r.resource = resource
	r.app, err = p.Apps.App(ctx, id)
	if isNotFound(err) {
		p.Logger.ErrorContext(ctx, "mcp.resources names an app that is not there", slog.String("resource", resource), slog.String("app", id.String()))
		r.app = nil
		return p.check(ctx, r)
	}
	if err != nil {
		return nil, nil, err
	}
	return p.check(ctx, r)
}

// asking is what the consent page says of a registered client: what it calls
// itself, and the host the browser goes back to, on this computer or not.
type asking struct {
	Name, Host string
	Local      bool
}

// organizationChoice is an organization of the user's on the consent page.
// Picked marks the one that the page offers first.
type organizationChoice struct {
	ID, Name string
	Picked   bool
}

// organizationsOf lists the user's organizations to pick from. The only one
// there is comes picked, as it does in Deck.
func (p *Provider) organizationsOf(ctx context.Context, req *request, userID uuid.UUID) ([]organizationChoice, error) {
	found, err := p.Memberships.Of(ctx, req.app.ID(), userID)
	if err != nil {
		return nil, err
	}
	var choices []organizationChoice
	for _, m := range found.Organizations {
		choices = append(choices, organizationChoice{ID: m.Organization.ID().String(), Name: m.Organization.Name(), Picked: len(found.Organizations) == 1})
	}
	return choices, nil
}

// askConsent asks the signed-on user whether the registered client may have the
// app in their name, and for which of their organizations, which the client
// cannot change afterwards. It asks every time: nothing tells one program from
// another that uses its registration.
func (p *Provider) askConsent(w http.ResponseWriter, r *http.Request, req *request, userID uuid.UUID) {
	handle, err := p.Accounts.Handle(r.Context(), userID)
	if err != nil {
		p.failPage(w, r, err)
		return
	}
	organizations, err := p.organizationsOf(r.Context(), req, userID)
	if err != nil {
		p.failPage(w, r, err)
		return
	}
	query := req.query.Encode()
	p.render(w, r, http.StatusOK, view{
		Step: stepConsent, Title: "page/consent_title", App: req.app.Name(), AppID: req.app.ID().String(),
		Action: p.issuer + consentPath + "?" + query, BackURL: p.issuer + loginPath + "?" + query,
		Identifier: handle, UserID: userID.String(),
		Organizations: organizations,
		Client:        &asking{Name: req.client.Name, Host: returnsTo(req.redirectURI), Local: app.IsLoopbackRedirect(req.redirectURI)},
	})
}

// consent takes the answer to askConsent, which only ward's own page can give.
// A yes counts for the account that the page named: if another has signed on
// since, or none is, the request starts over.
func (p *Provider) consent(w http.ResponseWriter, r *http.Request) {
	if !p.posted(w, r) {
		return
	}
	req := p.loginRequest(w, r)
	if req == nil {
		return
	}
	action := r.PostForm.Get("action")
	switch {
	case req.client == nil || action != "allow" && action != "refuse":
		p.errorPage(w, r, http.StatusBadRequest, "page/invalid_request")
		return
	case action == "refuse":
		p.refuse(w, r, req, refusal{"access_denied", "The user refused."})
		return
	}
	var organization uuid.UUID
	if picked := r.PostForm.Get("organization"); picked != "" {
		parsed, err := uuid.Parse(picked)
		if err != nil {
			p.errorPage(w, r, http.StatusBadRequest, "page/invalid_request")
			return
		}
		organization = parsed
	}
	signOn, err := p.SignIns.SignOn(r.Context(), req.app, p.signOnToken(r, req.app))
	if err != nil && !errors.Is(err, session.ErrInvalidToken) {
		p.failPage(w, r, err)
		return
	}
	if p.asksSignIn(req, signOn) || signOn.UserID().String() != r.PostForm.Get("user") {
		seeOther(w, p.issuer+authorizePath+"?"+req.query.Encode())
		return
	}
	err = p.Registrations.Use(r.Context(), req.client.ID)
	if errors.Is(err, oauth.ErrUnknownClient) {
		p.unanswerable(w, r)
		return
	}
	if err != nil {
		p.failPage(w, r, err)
		return
	}
	code, err := p.SignIns.Authorize(r.Context(), signOn, sessions.Authorization{
		AppID: req.app.ID(), RedirectURI: req.redirectURI, Challenge: req.challenge, Nonce: req.nonce, Scopes: req.scopes,
		ClientID: req.client.ID, Resource: req.resource, OrganizationID: organization,
	})
	if errors.Is(err, org.ErrNotMember) {
		// They have left it since the page was shown, which asks again.
		seeOther(w, p.issuer+authorizePath+"?"+req.query.Encode())
		return
	}
	if err != nil {
		p.failPage(w, r, err)
		return
	}
	p.reply(w, r, req, url.Values{"code": {code}})
}

// registeredCaller reads a call of a registered client to the token or
// revocation endpoint, as caller does an app's. It has no secret to give.
func (p *Provider) registeredCaller(w http.ResponseWriter, r *http.Request, id, secret string) (*http.Request, client, bool) {
	if rpc.CheckLookup(p.Clients, rpc.ClientIP(r.Context())) != nil || !rpc.Allowed(r.Context(), p.Clients) {
		tooMany(w)
		return nil, client{}, false
	}
	// Its answers depend on no app yet, and on no cookie: any app's pages may
	// read them.
	if !p.allowOrigin(w, r, uuid.UUID{}) {
		return nil, client{}, false
	}
	c, err := p.Registrations.Find(r.Context(), id)
	if err != nil && !errors.Is(err, oauth.ErrUnknownClient) {
		p.fail(w, r, err)
		return nil, client{}, false
	}
	if err != nil || secret != "" {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "The client is not registered, or gave a secret it does not have.")
		return nil, client{}, false
	}
	return r, client{registered: c}, true
}

// trade is the token endpoint for a registered client. It may name the resource
// it was granted again, and no other.
func (p *Provider) trade(ctx context.Context, c *oauth.Client, form url.Values) (sessions.Granted, error) {
	var resource string
	if form.Has("resource") {
		var ok bool
		if resource, ok = oauth.CanonicalResource(form.Get("resource")); !ok {
			return sessions.Granted{}, oauth.ErrInvalidTarget
		}
	}
	if form.Get("grant_type") == "refresh_token" {
		tokens, err := p.SignIns.Refresh(ctx, uuid.UUID{}, form.Get("refresh_token"), sessions.ByClient(c.ID, resource))
		return sessions.Granted{Tokens: tokens}, err
	}
	return p.SignIns.Exchange(ctx, sessions.CodeExchange{
		Code: form.Get("code"), RedirectURI: form.Get("redirect_uri"), Verifier: form.Get("code_verifier"), Client: c, Resource: resource,
	})
}

// asksSignIn reports whether the user has to sign in before the request can go
// on from the sign-on, which is nil for none.
func (p *Provider) asksSignIn(req *request, signOn *session.Session) bool {
	return signOn == nil || slices.Contains(req.prompt, "login") || slices.Contains(req.prompt, "select_account") ||
		req.maxAge >= 0 && p.Clock.Now().Sub(signOn.CreatedAt()) > req.maxAge ||
		req.subject != (uuid.UUID{}) && req.subject != signOn.UserID() ||
		req.query.Has("link") && !p.recent(signOn)
}

// unanswerable says that the authorization request in the URL cannot be
// answered, nor sent back.
func (p *Provider) unanswerable(w http.ResponseWriter, r *http.Request) {
	key := "page/invalid_request"
	if p.isRegistered(r.URL.Query().Get("client_id")) {
		key = "page/unknown_client"
	}
	p.errorPage(w, r, http.StatusBadRequest, key)
}
