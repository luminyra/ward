// Package clients holds the use cases of the programs that register themselves
// to sign users in to a configured resource, such as MCP clients.
package clients

import (
	"context"
	"slices"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/oauth"
	"github.com/luminyra/ward/pkg/clock"
)

// Throttle refuses a registration when its client address made too many.
type Throttle interface {
	AllowRegistration(ctx context.Context) error
}

// Service registers clients and finds them. All exported fields but
// RedirectURIs are required.
type Service struct {
	Clients  oauth.ClientRepository
	Throttle Throttle
	// RedirectURIs are the https ones that clients may have, each exactly.
	// Those of programs on the user's computer, http on a loopback address,
	// need no entry.
	RedirectURIs []string
	Clock        clock.Clock
}

// Register keeps a client with those of its redirect URIs that ward sends codes
// to. It fails with oauth.ErrInvalidRedirect when there are none, or too many.
func (s *Service) Register(ctx context.Context, name string, redirectURIs []string) (*oauth.Client, error) {
	if err := s.Throttle.AllowRegistration(ctx); err != nil {
		return nil, err
	}
	if len(redirectURIs) > app.MaxRedirectURIs {
		return nil, oauth.ErrInvalidRedirect
	}
	c, err := oauth.NewClient(name, slices.DeleteFunc(slices.Clone(redirectURIs), func(uri string) bool { return !s.permits(uri) }), s.Clock.Now())
	if err != nil {
		return nil, err
	}
	return c, s.Clients.Add(ctx, c)
}

// Find returns the client of the client_id, or oauth.ErrUnknownClient.
func (s *Service) Find(ctx context.Context, clientID string) (*oauth.Client, error) {
	id, err := oauth.ParseClientID(clientID)
	if err != nil {
		return nil, err
	}
	return s.Clients.Get(ctx, id)
}

// AllowsRedirect reports whether a sign-in of the client may return to uri: one
// that it registered, but for the port on a loopback address, and that the
// configuration, which may have changed since, still permits.
func (s *Service) AllowsRedirect(c *oauth.Client, uri string) bool {
	return s.permits(uri) && app.RedirectIn(c.RedirectURIs, uri)
}

func (s *Service) permits(uri string) bool {
	return app.IsLoopbackRedirect(uri) || app.IsWebRedirect(uri) && slices.Contains(s.RedirectURIs, uri)
}

// Use records that a user allowed the client something, which keeps its
// registration. It fails with oauth.ErrUnknownClient for one that is gone.
func (s *Service) Use(ctx context.Context, id uuid.UUID) error {
	return s.Clients.Use(ctx, id, s.Clock.Now())
}
