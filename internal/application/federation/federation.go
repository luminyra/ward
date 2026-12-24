// Package federation holds the use cases of signing in with another OpenID
// Provider, or with WeChat: sending a browser there, and reading who came
// back. Which account that is, sessions and accounts decide.
package federation

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/pkg/clock"
)

// Request is what ward asks a provider.
type Request struct {
	RedirectURI, State, Nonce, Verifier string
	// Fresh asks for the user to sign in again, not to go by a session of the
	// provider's.
	Fresh bool
	// Variant is the WeChat app, app.WeChatOpen or app.WeChatMP, of a WeChat
	// provider's sign-in.
	Variant string
}

// Answer is what a provider sends the browser back with.
type Answer struct {
	Code string
	// User is what Apple says of the person, on their first sign-in only.
	User string
}

// Upstream speaks to providers. It fails with ErrUnavailable or ErrRefused.
type Upstream interface {
	// URL is where the browser signs in at the provider.
	URL(ctx context.Context, p app.Provider, r Request) (string, error)
	// Exchange trades the answer for who signed in, checking that it answers
	// r.
	Exchange(ctx context.Context, p app.Provider, r Request, a Answer) (identity.External, error)
}

// Apps finds the app whose provider a flow uses.
type Apps interface {
	// Get fails with app.ErrNotFound for an unknown app.
	Get(ctx context.Context, id uuid.UUID) (*app.App, error)
}

// Service runs the sign-ins with providers. All fields are required.
type Service struct {
	Apps     Apps
	Flows    identity.FlowRepository
	Upstream Upstream
	// WeChat speaks to WeChat, for the providers of that kind.
	WeChat Upstream
	// RedirectURI is where every provider sends browsers back.
	RedirectURI string
	Clock       clock.Clock
}

// Start is a sign-in to begin.
type Start struct {
	App      *app.App
	Provider string
	// Query is that of the authorization request to come back to.
	Query string
	// LinkTo, if set, is the signed-on user linking the provider.
	LinkTo uuid.UUID
	// Fresh is Request.Fresh.
	Fresh bool
	// InWeChat reports a browser that is WeChat's own, where a WeChat
	// provider signs in with its Official Account.
	InWeChat bool
}

// Begin returns where to send the browser, and the token that it must come
// back with. It fails with app.ErrUnknownProvider, also for a WeChat provider
// with no app that works in the browser, and as Upstream.URL does.
func (s *Service) Begin(ctx context.Context, start Start) (location, token string, err error) {
	p, ok := start.App.Provider(start.Provider)
	if !ok {
		return "", "", app.ErrUnknownProvider
	}
	variant := p.WeChatVariant(start.InWeChat)
	if p.IsWeChat() && variant == "" {
		return "", "", app.ErrUnknownProvider
	}
	token, digest := identity.NewToken()
	nonce, _ := identity.NewToken()
	verifier, _ := identity.NewToken()
	// A PKCE verifier has 43 characters or more.
	more, _ := identity.NewToken()
	f := &identity.Flow{
		Digest: digest, AppID: start.App.ID(), Query: start.Query, Provider: p.ID, Nonce: nonce, Verifier: verifier + more,
		Variant: variant, LinkTo: start.LinkTo, ExpiresAt: s.Clock.Now().Add(identity.RedirectLifetime),
	}
	r := s.request(f, token)
	r.Fresh = start.Fresh
	location, err = s.upstream(p).URL(ctx, p, r)
	if err != nil {
		return "", "", err
	}
	return location, token, s.Flows.Add(ctx, f)
}

func (s *Service) request(f *identity.Flow, state string) Request {
	return Request{RedirectURI: s.RedirectURI, State: state, Nonce: f.Nonce, Verifier: f.Verifier, Variant: f.Variant}
}

// upstream is what speaks to the provider.
func (s *Service) upstream(p app.Provider) Upstream {
	if p.IsWeChat() {
		return s.WeChat
	}
	return s.Upstream
}

// Return takes the flow that the provider sent the browser back from, once.
// It fails with identity.ErrNoFlow.
func (s *Service) Return(ctx context.Context, token string) (*identity.Flow, error) {
	return s.live(ctx, token, false, s.Flows.Take)
}

// Identify returns who signed in at the provider of a returned flow.
func (s *Service) Identify(ctx context.Context, f *identity.Flow, token string, a Answer) (identity.External, error) {
	found, err := s.Apps.Get(ctx, f.AppID)
	if err != nil {
		return identity.External{}, err
	}
	p, ok := found.Provider(f.Provider)
	if !ok {
		return identity.External{}, app.ErrUnknownProvider
	}
	e, err := s.upstream(p).Exchange(ctx, p, s.request(f, token), a)
	if err != nil {
		return identity.External{}, err
	}
	e.Picture = string(p.PictureOf(e.Picture))
	return e, nil
}

// Hold keeps an identity of no account until its owner signs in to one, and
// returns the token that names it.
func (s *Service) Hold(ctx context.Context, f *identity.Flow, e identity.External) (string, error) {
	token, digest := identity.NewToken()
	return token, s.Flows.Add(ctx, &identity.Flow{
		Digest: digest, AppID: f.AppID, Query: f.Query, Provider: f.Provider, External: &e,
		ExpiresAt: s.Clock.Now().Add(identity.LinkLifetime),
	})
}

// Held returns the identity that waits under the token, or identity.ErrNoFlow.
func (s *Service) Held(ctx context.Context, token string) (*identity.Flow, error) {
	return s.live(ctx, token, true, s.Flows.Get)
}

// Release forgets the identity that waits under the token and returns it.
func (s *Service) Release(ctx context.Context, token string) (*identity.Flow, error) {
	return s.live(ctx, token, true, s.Flows.Take)
}

// live finds, by read, the flow of the token that has not expired and waits
// for what the caller expects.
func (s *Service) live(ctx context.Context, token string, held bool,
	read func(context.Context, [32]byte) (*identity.Flow, error)) (*identity.Flow, error) {
	if token == "" {
		return nil, identity.ErrNoFlow
	}
	f, err := read(ctx, identity.Digest(token))
	if err != nil {
		return nil, err
	}
	if (f.External != nil) != held || !s.Clock.Now().Before(f.ExpiresAt) {
		return nil, identity.ErrNoFlow
	}
	return f, nil
}
