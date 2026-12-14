package oidc

import (
	"net/http"
	"strings"
	"time"

	"github.com/luminyra/ward/internal/domain/app"
)

// The sign-on of a browser is a cookie for each pool of users, holding the
// token of its session. Lax keeps it out of other sites' posts and frames,
// and __Host- keeps a subdomain from setting it.
func (p *Provider) cookie(a *app.App, value string, maxAge int) *http.Cookie {
	return p.named("ward_sso_"+a.PoolID().String(), value, maxAge)
}

// named is a cookie of ward's own pages, which no script reads.
func (p *Provider) named(name, value string, maxAge int) *http.Cookie {
	secure := strings.HasPrefix(p.origin, "https://")
	if secure {
		name = "__Host-" + name
	}
	//nolint:gosec // Not Secure only for an issuer on plain http, in development.
	return &http.Cookie{Name: name, Value: value, Path: "/", MaxAge: maxAge, Secure: secure, HttpOnly: true, SameSite: http.SameSiteLaxMode}
}

// signOnToken returns the token of the browser's sign-on to the app's pool,
// or "".
func (p *Provider) signOnToken(r *http.Request, a *app.App) string {
	c, err := r.Cookie(p.cookie(a, "", 0).Name)
	if err != nil {
		return ""
	}
	return c.Value
}

// keep sets the sign-on's cookie until the token expires.
func (p *Provider) keep(w http.ResponseWriter, a *app.App, token string, expiresAt time.Time) {
	http.SetCookie(w, p.cookie(a, token, max(1, int(expiresAt.Sub(p.Clock.Now()).Seconds()))))
}

// forget removes the sign-on's cookie.
func (p *Provider) forget(w http.ResponseWriter, a *app.App) {
	http.SetCookie(w, p.cookie(a, "", -1))
}
