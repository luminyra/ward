// Package authz defines Ward's online, resource-scoped delegation protocol.
// Callers present a Ward access token. The server derives the actor from
// that session and loads current roles, even when the token predates a change.
package authz

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"uuid"
)

const (
	// Prefix is the path under which the delegation API is served.
	Prefix = "/v1/authz/"
	// Allow is the effect of a Decision that permits the operation.
	Allow = "allow"
	// Deny is the effect of a Decision that refuses the operation.
	Deny = "deny"
	// NeedsApproval is the effect of a Decision that permits the operation
	// once its grantor approves it.
	NeedsApproval = "needs_approval"
	// Issues is the action of listing a repository's GitHub issues with a
	// Coffer credential.
	Issues = "github.issues.list"
	// CreateSandbox is the action of creating an Atoll sandbox from a
	// template.
	CreateSandbox = "sandbox.create"
)

// The kinds of principals.
const (
	// KindUser is a person, or an account that signs in like one.
	KindUser = "user"
	// KindMachine is a machine of the app, such as an AI agent, which signs
	// in with a key. Its ID is machine_ and a UUID.
	KindMachine = "machine"
)

// MaxPrincipals is how many principals one request may ask about.
const MaxPrincipals = 16

// MaxLifetime is the longest a delegation may last: Request.Expires must
// be no later than this from its creation.
const MaxLifetime = 90 * 24 * time.Hour

// Actor is the caller of the delegation API, as the server derives it from
// the access token's live session and the user's current roles. Agent,
// Manager and Builder say what the roles allow: acting under delegations,
// issuing them, and creating sandboxes without one.
//
// The caller may be a machine: User is then its ID, machine_ and a UUID, and
// Session is empty. A machine is always an Agent and never a Manager,
// whatever roles it holds.
type Actor struct {
	App     string `json:"app_id"`
	User    string `json:"user_id"`
	Session string `json:"session_id"`
	Kind    string `json:"kind,omitempty"`
	Owner   string `json:"owner_id,omitempty"`
	Org     string `json:"organization_id,omitempty"`
	Agent   bool   `json:"agent"`
	Manager bool   `json:"manager"`
	Builder bool   `json:"builder"`

	// Key is the key a machine's token was issued for. Authenticate sets it
	// for the handler to check; it is not part of the protocol.
	Key string `json:"-"`
}

// Principal is a user or machine as ward knows it now, not as a token
// remembers it.
type Principal struct {
	ID   string `json:"id"`
	Kind string `json:"kind"`
	// Name is the display name, for people to read. It is not unique and
	// its holder may choose it.
	Name string `json:"name,omitempty"`
	App  string `json:"app_id"`
	Org  string `json:"organization_id,omitempty"`
	// MachineKind is a machine's kind, such as agent, which its app chose.
	MachineKind string `json:"machine_kind,omitempty"`
	// Owner is the user who owns a machine; empty when its app does.
	Owner string `json:"owner_id,omitempty"`
	// OwnerActive says that a machine's owner may sign in, or that it has
	// none.
	OwnerActive bool `json:"owner_active,omitempty"`
	// Active says that the principal may act: a user who may sign in, or a
	// machine that is not disabled and whose owner is active.
	Active bool `json:"active"`
	// Roles are those in the app and OrgRoles those in Org.
	Roles    []string `json:"roles,omitempty"`
	OrgRoles []string `json:"organization_roles,omitempty"`
	// Agent, Manager and Builder are as in Actor. All are false for a
	// principal that is not active.
	Agent   bool `json:"agent"`
	Manager bool `json:"manager"`
	Builder bool `json:"builder"`
}

// PrincipalsRequest asks about up to MaxPrincipals principals by ID.
type PrincipalsRequest struct {
	Principals []string `json:"principals"`
}

// Principals answers a PrincipalsRequest: the caller, always active, and
// those asked about that the caller may know of, by ID.
//
// A caller in an organization may know of its members and machines. One in
// no organization may know of itself, of its owner when it is a machine, and
// of the machines in no organization that the same user owns. Any other ID
// is absent, whether or not it exists: treat an absent principal as one that
// may not act.
type Principals struct {
	Caller     Principal            `json:"caller"`
	Principals map[string]Principal `json:"principals"`
}

// Scope identifies exactly one operation. Resource is the credential ID
// for Coffer and the template name for Atoll.
type Scope struct {
	Target     string `json:"target"`
	Resource   string `json:"resource"`
	Action     string `json:"action"`
	Repository string `json:"repository_id,omitempty"`
}

// Request asks for a delegation of Scope to Subject, an agent user of the
// same app and organization, until Expires, which is in the future and at
// most MaxLifetime away. With Approval, each use needs the grantor's
// approval.
type Request struct {
	Scope
	Subject  string    `json:"subject"`
	Expires  time.Time `json:"expires_at"`
	Approval bool      `json:"approval_required"`
}

// Grant is a delegation that a manager, its Grantor, issued. Version
// changes with each change, such as a revocation, which sets Revoked.
type Grant struct {
	Request
	ID      string     `json:"id"`
	App     string     `json:"app_id"`
	Org     string     `json:"organization_id,omitempty"`
	Grantor string     `json:"grantor"`
	Version int64      `json:"version"`
	Revoked *time.Time `json:"revoked_at,omitempty"`
}

// Check asks whether the caller may perform Scope, under the delegation
// GrantID when it acts for a grantor.
type Check struct {
	Scope
	GrantID string `json:"grant_id,omitempty"`
}

// Decision answers a Check. Effect is Allow, Deny or NeedsApproval, and
// Reason says why, such as delegated, revoked or expired. Version is that
// of the grant decided on, for consumers to detect later changes.
type Decision struct {
	ID      string `json:"decision_id"`
	Actor   Actor  `json:"actor"`
	Grantor string `json:"grantor,omitempty"`
	Version int64  `json:"version"`
	Effect  string `json:"effect"`
	Reason  string `json:"reason"`
}

var (
	// ErrDenied is a missing or invalid session, or a refused operation.
	ErrDenied = errors.New("ward: permission denied")
	// ErrInvalid is a malformed request.
	ErrInvalid = errors.New("ward: invalid delegation")
	// ErrUnavailable is a failure to reach a decision, such as an
	// unreachable server; consumers stop rather than proceed.
	ErrUnavailable = errors.New("ward: authorization unavailable")
	// ErrRateLimited is a caller over its request budget, answered with 429.
	// It matches ErrUnavailable too, so that consumers that stop on
	// ErrUnavailable stop on it.
	ErrRateLimited = fmt.Errorf("%w: rate limited", ErrUnavailable)
)

// Client sends access tokens only to the configured Ward origin.
type Client struct {
	base string
	http *http.Client
}

// NewClient returns the client of the Ward at base, an HTTPS origin, or a
// loopback HTTP origin for local tests. It does not follow redirects.
func NewClient(base string) (*Client, error) {
	u, err := url.Parse(base)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" && u.Path != "/" {
		return nil, fmt.Errorf("ward: expected an origin")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "::1" || u.Hostname() == "localhost")) {
		return nil, fmt.Errorf("ward: HTTPS required outside loopback")
	}
	return &Client{strings.TrimSuffix(base, "/"), &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}, nil
}

// NewClientWith sends access tokens to origin with client, which secures
// the calls, such as the client of github.com/luminyra/obs/oteltrans that
// reaches a service by name with mutual TLS. The client must not follow
// redirects. origin is an http or https origin.
func NewClientWith(origin string, client *http.Client) (*Client, error) {
	u, err := url.Parse(origin)
	if err != nil || client == nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" ||
		u.Path != "" && u.Path != "/" || u.Scheme != "https" && u.Scheme != "http" {
		return nil, fmt.Errorf("ward: expected an origin and a client")
	}
	return &Client{strings.TrimSuffix(origin, "/"), client}, nil
}

func (c *Client) send(ctx context.Context, token, method, path string, in, out any) error {
	var body bytes.Buffer
	if in != nil {
		if err := json.NewEncoder(&body).Encode(in); err != nil {
			return ErrInvalid
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+Prefix+path, &body)
	if err != nil {
		return ErrInvalid
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return ErrUnavailable
	}
	defer drain(res.Body)
	switch res.StatusCode {
	case http.StatusOK:
		if json.NewDecoder(io.LimitReader(res.Body, maxBody)).Decode(out) != nil {
			return ErrUnavailable
		}
		return nil
	case http.StatusBadRequest:
		return ErrInvalid
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return ErrDenied
	case http.StatusTooManyRequests:
		return ErrRateLimited
	default:
		return ErrUnavailable
	}
}

// maxBody bounds the bodies read and written by the API.
const maxBody = 16384

// drain reads what is left of a bounded part of body and closes it, so
// that its connection can be reused.
func drain(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, maxBody))
	_ = body.Close()
}

// Current returns the actor of token.
func (c *Client) Current(ctx context.Context, token string) (Actor, error) {
	var a Actor
	err := c.send(ctx, token, http.MethodGet, "identity", nil, &a)
	return a, err
}

// Principals returns the caller of token and the principals ids as they are
// now. It fails with ErrDenied when the caller may not act: its session has
// ended, or, for a machine, it is disabled, its key is gone or its owner may
// no longer sign in.
func (c *Client) Principals(ctx context.Context, token string, ids ...string) (Principals, error) {
	var p Principals
	if len(ids) > MaxPrincipals {
		return p, ErrInvalid
	}
	err := c.send(ctx, token, http.MethodPost, "principals", PrincipalsRequest{Principals: append([]string{}, ids...)}, &p)
	return p, err
}

// Create issues the delegation r as the manager of token, after Coffer
// confirms that the manager may use the credential.
func (c *Client) Create(ctx context.Context, token string, r Request) (Grant, error) {
	var g Grant
	err := c.send(ctx, token, http.MethodPost, "grants", r, &g)
	return g, err
}

// Get returns the delegation id, which the manager of token issued or may
// manage.
func (c *Client) Get(ctx context.Context, token, id string) (Grant, error) {
	var g Grant
	if !validID(id) {
		return g, ErrInvalid
	}
	err := c.send(ctx, token, http.MethodGet, "grants/"+id, nil, &g)
	return g, err
}

// Revoke revokes the delegation id and returns it; revoking it again
// changes nothing.
func (c *Client) Revoke(ctx context.Context, token, id string) (Grant, error) {
	var g Grant
	if !validID(id) {
		return g, ErrInvalid
	}
	err := c.send(ctx, token, http.MethodDelete, "grants/"+id, nil, &g)
	return g, err
}

// Check decides whether the caller of token may perform q. Consumers check
// the Effect on every request.
func (c *Client) Check(ctx context.Context, token string, q Check) (Decision, error) {
	var d Decision
	err := c.send(ctx, token, http.MethodPost, "check", q, &d)
	return d, err
}

func validID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id && u != (uuid.UUID{})
}
