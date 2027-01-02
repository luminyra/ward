package oauth

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"time"
	"unicode"
	"uuid"

	"github.com/luminyra/veto"
)

// ClientPrefix starts the ID of a registered client, which tells it from that
// of an app.
const ClientPrefix = "mcp_"

// The bounds of what a client registers. It costs whoever asks nothing, so
// ward keeps little of it.
const (
	maxClientName     = 100
	maxClientRedirect = 500
	// MaxUnusedClients is how many registrations nobody allowed anything yet
	// are kept: a new one takes the place of the oldest.
	MaxUnusedClients = 10_000
)

// How long registrations are kept: one that nobody allowed anything since it
// was made, and one that was, since the last time, once it has no session.
const (
	UnusedClientLifetime = 7 * 24 * time.Hour
	UsedClientLifetime   = 180 * 24 * time.Hour
)

// unnamed is what a client is called that gives no name.
const unnamed = "MCP client"

var (
	// ErrUnknownClient reports a client that is not registered, or no more.
	ErrUnknownClient = errors.New("oauth: unknown client")
	// ErrInvalidRedirect reports a registration without a redirect URI that
	// ward sends codes to.
	ErrInvalidRedirect = errors.New("oauth: no allowed redirect URI")
	// ErrInvalidTarget reports a resource other than the one that was granted.
	ErrInvalidTarget = errors.New("oauth: invalid target")
)

// Client is a program that registered itself, as RFC 7591 describes, to sign
// users in to a configured resource: an MCP client, such as Claude Code.
// Anyone may register, so that nothing it says of itself is known to be true.
type Client struct {
	ID uuid.UUID
	// Name is what it calls itself.
	Name         string
	RedirectURIs []string
	CreatedAt    time.Time
}

// NewClient returns a client of the name, without what cannot be shown in it,
// or fails with ErrInvalidRedirect.
func NewClient(name string, redirectURIs []string, now time.Time) (*Client, error) {
	if len(redirectURIs) == 0 {
		return nil, ErrInvalidRedirect
	}
	for _, uri := range redirectURIs {
		if len(uri) > maxClientRedirect {
			return nil, ErrInvalidRedirect
		}
	}
	return &Client{ID: uuid.New(), Name: clientName(name), RedirectURIs: redirectURIs, CreatedAt: now}, nil
}

// clientName keeps what can be shown of a name on one line. Dropping the
// rest keeps marks that turn the direction of the text around out of ward's
// pages.
func clientName(name string) string {
	name = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case !unicode.IsPrint(r):
			return -1
		}
		return r
	}, name)
	name = strings.Join(strings.Fields(name), " ")
	if runes := []rune(name); len(runes) > maxClientName {
		name = strings.TrimSpace(string(runes[:maxClientName]))
	}
	if name == "" {
		return unnamed
	}
	return name
}

// PublicID is the client_id that the client gives.
func (c *Client) PublicID() string { return ClientPrefix + c.ID.String() }

// ParseClientID returns the ID that a client_id names, or ErrUnknownClient.
func ParseClientID(s string) (uuid.UUID, error) {
	raw, ok := strings.CutPrefix(s, ClientPrefix)
	id, err := uuid.Parse(raw)
	if !ok || err != nil || ClientPrefix+id.String() != s {
		return uuid.UUID{}, ErrUnknownClient
	}
	return id, nil
}

// ClientRepository stores registered clients.
type ClientRepository interface {
	// Add keeps the client, and no more than MaxUnusedClients of those that
	// nobody allowed anything.
	Add(ctx context.Context, c *Client) error
	// Get returns the client, or ErrUnknownClient.
	Get(ctx context.Context, id uuid.UUID) (*Client, error)
	// Use records that a user allowed the client something, or fails with
	// ErrUnknownClient.
	Use(ctx context.Context, id uuid.UUID, now time.Time) error
}

// Resources are the resources that registered clients may ask for, such as
// https://deck.example.com/mcp: the app whose tokens each one takes, by its
// canonical URL.
type Resources map[string]uuid.UUID

// CanonicalResource returns the URL of a resource as Resources has it, or
// false for one that is none (RFC 8707 section 2): an absolute http or https
// URL without a fragment. URLs that differ by the case of the scheme and host,
// the default port or a lone slash for the path are one.
func CanonicalResource(s string) (string, bool) {
	if len(s) > 2000 || strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r >= 0x7f || r == '#' }) {
		return "", false
	}
	u, err := url.Parse(s)
	if err != nil || u.Scheme != "https" && u.Scheme != "http" || u.Hostname() == "" || u.User != nil {
		return "", false
	}
	host := strings.ToLower(u.Host)
	if port := u.Port(); port == "" || port == "443" && u.Scheme == "https" || port == "80" && u.Scheme == "http" {
		host = strings.TrimSuffix(host, ":"+port)
	}
	canonical := u.Scheme + "://" + host
	if path := u.EscapedPath(); path != "/" {
		canonical += path
	}
	if u.RawQuery != "" {
		canonical += "?" + u.RawQuery
	}
	return canonical, true
}

// IsResource reports whether the URL can be configured as a resource: https,
// or http on the machine itself, where no one else reads its tokens.
func IsResource(s string) bool {
	if _, ok := CanonicalResource(s); !ok {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && (u.Scheme == "https" || veto.Loopback(u.Hostname()) || veto.Localhost(u.Hostname()))
}
