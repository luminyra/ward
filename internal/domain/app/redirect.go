package app

import (
	"net/url"
	"slices"
	"strings"

	"github.com/luminyra/veto"
)

// MaxRedirectURIs bounds each list of an app's redirect URIs.
const MaxRedirectURIs = 20

// Redirects are where ward may send a browser back to an app that signs its
// users in at ward's login page. An app without URIs does not.
type Redirects struct {
	// URIs receive the authorization codes.
	URIs []string
	// PostLogoutURIs receive the browser after a sign-out.
	PostLogoutURIs []string
}

// SetRedirects replaces the app's redirect URIs. Each is an https URL, an
// http one on a loopback address, or an app's own scheme with a dot, such as
// com.example.app:/callback, and has no fragment.
func (a *App) SetRedirects(r Redirects) error {
	rule := veto.NewRule("INVALID_REDIRECT_URI",
		"must be an https URL, http on a loopback address, or a scheme such as com.example.app:/callback, without a fragment",
		isRedirectURI)
	uri := func(s string) error { return rule(s) }
	if err := veto.All(
		veto.Field("redirect_uris", r.URIs, veto.MaxItems[string](MaxRedirectURIs)),
		veto.Each("redirect_uris", r.URIs, uri),
		veto.Field("post_logout_redirect_uris", r.PostLogoutURIs, veto.MaxItems[string](MaxRedirectURIs)),
		veto.Each("post_logout_redirect_uris", r.PostLogoutURIs, uri),
	); err != nil {
		return err
	}
	unique := func(uris []string) []string {
		uris = slices.Clone(uris)
		slices.Sort(uris)
		return slices.Compact(uris)
	}
	a.redirects = Redirects{URIs: unique(r.URIs), PostLogoutURIs: unique(r.PostLogoutURIs)}
	return nil
}

// Redirects returns the app's redirect URIs.
func (a *App) Redirects() Redirects {
	return Redirects{URIs: slices.Clone(a.redirects.URIs), PostLogoutURIs: slices.Clone(a.redirects.PostLogoutURIs)}
}

// AllowsRedirect reports whether a sign-in may return to uri: one of the
// app's redirect URIs exactly, or, for http on a loopback address, one of
// them but for the port, which a native app picks as it starts.
func (a *App) AllowsRedirect(uri string) bool { return RedirectIn(a.redirects.URIs, uri) }

// RedirectIn reports whether uri is one of the registered redirect URIs, as
// AllowsRedirect says.
func RedirectIn(registered []string, uri string) bool {
	if slices.Contains(registered, uri) {
		return true
	}
	anyPort, ok := withoutLoopbackPort(uri)
	return ok && slices.ContainsFunc(registered, func(one string) bool {
		other, ok := withoutLoopbackPort(one)
		return ok && other == anyPort
	})
}

// IsLoopbackRedirect reports whether uri is a redirect URI of a program on the
// user's own computer: http on a loopback address.
func IsLoopbackRedirect(uri string) bool {
	_, ok := withoutLoopbackPort(uri)
	return ok
}

// IsWebRedirect reports whether uri is a redirect URI on https.
func IsWebRedirect(uri string) bool {
	return strings.HasPrefix(uri, "https://") && isRedirectURI(uri)
}

// AllowsPostLogout reports whether a sign-out may return to uri.
func (a *App) AllowsPostLogout(uri string) bool {
	return slices.Contains(a.redirects.PostLogoutURIs, uri)
}

func isRedirectURI(s string) bool {
	// A space or control character could not be stored or compared.
	if len(s) > 2000 || strings.ContainsFunc(s, func(r rune) bool { return r <= ' ' || r >= 0x7f }) {
		return false
	}
	u, err := url.Parse(s)
	if err != nil || u.Fragment != "" || strings.Contains(s, "#") || u.User != nil {
		return false
	}
	switch u.Scheme {
	case "https":
		return u.Hostname() != ""
	case "http":
		return veto.Loopback(u.Hostname())
	}
	return strings.Contains(u.Scheme, ".")
}

// withoutLoopbackPort returns an http loopback URI without its port.
func withoutLoopbackPort(uri string) (string, bool) {
	if !isRedirectURI(uri) {
		return "", false
	}
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "http" {
		return "", false
	}
	if host := u.Hostname(); strings.Contains(host, ":") {
		u.Host = "[" + host + "]"
	} else {
		u.Host = host
	}
	return u.String(), true
}
