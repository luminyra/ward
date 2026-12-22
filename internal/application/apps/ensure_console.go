package apps

import (
	"context"
	"errors"
	"net/url"
	"slices"
	"strings"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/app"
)

// EnsureConsole makes the app that administrators sign in to work for the web
// console at URL: it creates the app unless there is one, lets it sign in by
// password, and adds URL to where it may be used and return to, keeping what
// it had.
type EnsureConsole struct{ URL string }

// Validate checks the URL.
func (c EnsureConsole) Validate() error {
	_, _, err := consoleAt(c.URL)
	return err
}

// consoleAt returns the address that the console at s has ward return to, its
// page without a query or fragment, and the origin it calls ward from.
func consoleAt(s string) (page, origin string, err error) {
	u, err := url.Parse(strings.TrimSpace(s))
	if err == nil && u.RawQuery == "" && u.Fragment == "" && u.User == nil {
		if !strings.HasSuffix(u.Path, "/") {
			u = u.JoinPath("/")
		}
		parsed, err := app.ParseOrigin(u.Scheme + "://" + u.Host)
		if err == nil {
			return string(parsed) + u.EscapedPath(), string(parsed), nil
		}
	}
	return "", "", veto.Field("url", s, func(string) error {
		return veto.Fail("CONSOLE_URL", "must be the https URL of the console, or an http one on a loopback address, without a query")
	})
}

type ensureConsole struct{ m *Manager }

func (h ensureConsole) Handle(ctx context.Context, c EnsureConsole) (*app.App, error) {
	m := h.m
	page, origin, err := consoleAt(c.URL)
	if err != nil {
		return nil, err
	}
	admit := func(a *app.App) error {
		r := a.Redirects()
		r.URIs, r.PostLogoutURIs = append(r.URIs, page), append(r.PostLogoutURIs, page)
		if err := a.SetRedirects(r); err != nil {
			return err
		}
		origins := []string{origin}
		for _, o := range a.AllowedOrigins() {
			origins = append(origins, string(o))
		}
		if err := a.SetAllowedOrigins(origins); err != nil {
			return err
		}
		if a.SignsIn(app.Password) {
			return nil
		}
		return a.SetSignIn(append(slices.Clone(a.SignIn()), app.Password))
	}
	defer m.Cache.ForgetOrigins()
	a, err := m.update(ctx, m.Console, admit)
	if !errors.Is(err, app.ErrNotFound) {
		return a, err
	}
	if a, err = app.NewConsole(m.Console, m.Clock.Now()); err != nil {
		return nil, err
	}
	if err := admit(a); err != nil {
		return nil, err
	}
	defer m.Cache.ForgetApp(a.ID())
	return a, m.Apps.Add(ctx, a)
}

// EnsureConsole makes the app that administrators sign in to work for the web
// console at the URL, creating it if need be. Doing so again changes nothing.
func (m *Manager) EnsureConsole(ctx context.Context, consoleURL string) (*app.App, error) {
	return m.commands().ensureConsole.Handle(ctx, EnsureConsole{URL: consoleURL})
}
