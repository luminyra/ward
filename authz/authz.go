// Package authz is how the platform's services ask Ward who the holder of an
// access token is, and what is true of that principal and others at this
// moment: their state, their organization and their roles, even when the
// token predates a change. What anyone may do is for the asking service to
// decide.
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

// Prefix is the path under which Ward serves the API.
const Prefix = "/v1/authz/"

// ReasonDisabled is the reason, in the details of a 404's problem, of a Ward
// that has the API turned off. The client returns it as ErrDisabled.
const ReasonDisabled = "AUTHZ_DISABLED"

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

// Actor is whom an access token is of, as Authenticate finds it in the token
// and, for a user, its live session.
type Actor struct {
	// Kind is KindMachine for a machine; anything else is a user.
	Kind string
	// App and Org are the app and the organization the token speaks for. Org
	// is empty without one.
	App, Org string
	// User is the user's ID or the machine's, machine_ and a UUID.
	User string
	// Key is the key a machine's token was issued for, for the handler to
	// check that the machine still has it.
	Key string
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
	// Agent, Manager and Builder say what the roles make of the principal: a
	// workload that acts for others, one who may manage an organization's
	// credentials, or their own outside organizations, and one who may create
	// sandboxes. A machine is always an Agent and never a Manager, whatever
	// roles it holds. All are false for a principal that is not active.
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

var (
	// ErrDenied is a token that is not good now, or a service that Ward does
	// not serve.
	ErrDenied = errors.New("ward: permission denied")
	// ErrInvalid is a malformed request.
	ErrInvalid = errors.New("ward: invalid request")
	// ErrUnavailable is a failure to get an answer, such as from an
	// unreachable server; consumers stop rather than proceed.
	ErrUnavailable = errors.New("ward: authorization unavailable")
	// ErrRateLimited is a caller over its request budget, answered with 429.
	// It matches ErrUnavailable too, so that consumers that stop on
	// ErrUnavailable stop on it.
	ErrRateLimited = fmt.Errorf("%w: rate limited", ErrUnavailable)
	// ErrDisabled is a Ward that has the API turned off, whoever asks. It
	// matches ErrUnavailable too: the setting is wrong, not the caller.
	ErrDisabled = fmt.Errorf("%w: the principal lookups are off; set authz.enabled in ward's configuration", ErrUnavailable)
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
	case http.StatusUnauthorized, http.StatusForbidden:
		return ErrDenied
	case http.StatusNotFound:
		if disabled(res.Body) {
			return ErrDisabled
		}
		return fmt.Errorf("%w: the server has no %s", ErrUnavailable, Prefix+path)
	case http.StatusTooManyRequests:
		return ErrRateLimited
	default:
		return ErrUnavailable
	}
}

// disabled reports whether the body of a 404 is Ward's word that the API is
// off, rather than, say, that of a server that is no Ward.
func disabled(body io.Reader) bool {
	var problem struct {
		Details []struct {
			Reason string `json:"reason"`
		} `json:"details"`
	}
	if json.NewDecoder(io.LimitReader(body, maxBody)).Decode(&problem) != nil {
		return false
	}
	for _, d := range problem.Details {
		if d.Reason == ReasonDisabled {
			return true
		}
	}
	return false
}

// maxBody bounds the bodies read and written by the API.
const maxBody = 16384

// drain reads what is left of a bounded part of body and closes it, so
// that its connection can be reused.
func drain(body io.ReadCloser) {
	_, _ = io.Copy(io.Discard, io.LimitReader(body, maxBody))
	_ = body.Close()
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

func validID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id && u != (uuid.UUID{})
}
