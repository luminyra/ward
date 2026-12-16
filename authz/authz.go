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
	Prefix        = "/v1/authz/"
	Allow         = "allow"
	Deny          = "deny"
	NeedsApproval = "needs_approval"
	Issues        = "github.issues.list"
	CreateSandbox = "sandbox.create"
)

type Actor struct {
	App     string `json:"app_id"`
	User    string `json:"user_id"`
	Session string `json:"session_id"`
	Org     string `json:"organization_id,omitempty"`
	Agent   bool   `json:"agent"`
	Manager bool   `json:"manager"`
	Builder bool   `json:"builder"`
}

// Scope identifies exactly one operation. Resource is the credential ID
// for Coffer and the template name for Atoll.
type Scope struct {
	Target     string `json:"target"`
	Resource   string `json:"resource"`
	Action     string `json:"action"`
	Repository string `json:"repository_id,omitempty"`
}

type Request struct {
	Scope
	Subject  string    `json:"subject"`
	Expires  time.Time `json:"expires_at"`
	Approval bool      `json:"approval_required"`
}

type Grant struct {
	Request
	ID      string     `json:"id"`
	App     string     `json:"app_id"`
	Org     string     `json:"organization_id,omitempty"`
	Grantor string     `json:"grantor"`
	Version int64      `json:"version"`
	Revoked *time.Time `json:"revoked_at,omitempty"`
}

type Check struct {
	Scope
	GrantID string `json:"grant_id,omitempty"`
}

type Decision struct {
	ID      string `json:"decision_id"`
	Actor   Actor  `json:"actor"`
	Grantor string `json:"grantor,omitempty"`
	Version int64  `json:"version"`
	Effect  string `json:"effect"`
	Reason  string `json:"reason"`
}

var (
	ErrDenied      = errors.New("ward: permission denied")
	ErrInvalid     = errors.New("ward: invalid delegation")
	ErrUnavailable = errors.New("ward: authorization unavailable")
)

// Client sends access tokens only to the configured Ward origin.
type Client struct {
	base string
	http *http.Client
}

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
	defer res.Body.Close()
	switch res.StatusCode {
	case http.StatusOK:
		if json.NewDecoder(io.LimitReader(res.Body, 16384)).Decode(out) != nil {
			return ErrUnavailable
		}
		return nil
	case 400:
		return ErrInvalid
	case 401, 403, 404:
		return ErrDenied
	default:
		return ErrUnavailable
	}
}

func (c *Client) Current(ctx context.Context, token string) (a Actor, err error) {
	err = c.send(ctx, token, "GET", "identity", nil, &a)
	return
}
func (c *Client) Create(ctx context.Context, token string, r Request) (g Grant, err error) {
	err = c.send(ctx, token, "POST", "grants", r, &g)
	return
}
func (c *Client) Get(ctx context.Context, token, id string) (g Grant, err error) {
	if !validID(id) {
		return g, ErrInvalid
	}
	err = c.send(ctx, token, "GET", "grants/"+id, nil, &g)
	return
}
func (c *Client) Revoke(ctx context.Context, token, id string) (g Grant, err error) {
	if !validID(id) {
		return g, ErrInvalid
	}
	err = c.send(ctx, token, "DELETE", "grants/"+id, nil, &g)
	return
}
func (c *Client) Check(ctx context.Context, token string, q Check) (d Decision, err error) {
	err = c.send(ctx, token, "POST", "check", q, &d)
	return
}
func validID(id string) bool {
	u, err := uuid.Parse(id)
	return err == nil && u.String() == id && u != (uuid.UUID{})
}
