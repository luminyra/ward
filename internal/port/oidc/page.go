package oidc

import (
	"bytes"
	"crypto/rand"
	"embed"
	"html/template"
	"net/http"

	"github.com/luminyra/glot"
)

//go:embed templates
var templates embed.FS

var page = template.Must(template.ParseFS(templates, "templates/*.html"))

// view is what a page shows. Step picks its content.
type view struct {
	Step string
	// Title is the key of the page's heading, or "" for signing in.
	Title string
	// App names the app being signed in to or out of.
	App string
	// Action is where the page's forms post.
	Action      string
	Identifier  string
	ChallengeID string
	// The ways the app signs in.
	Password, Code, Passkey bool
	// SignUpURL and ForgotURL lead to the pages of those, and BackURL to the
	// login page; each is "" when there is none to offer.
	SignUpURL, ForgotURL, BackURL string
	// IdentifierLabel is the key of what to sign up with.
	IdentifierLabel string
	// Token is that of an email's link.
	Token string
	// Message says something, and Error that something went wrong.
	Message, Error string

	// L translates the page's own words, and Nonce admits its style and
	// script; render sets both.
	L     *glot.Localizer
	Nonce string
}

// The other pages, besides the steps of signing in.
const (
	stepMessage = "message"
	stepLogout  = "logout"
	stepSignUp  = "signup"
	stepForgot  = "forgot"
	stepReset   = "reset"
	stepVerify  = "verify"
	stepResend  = "resend"
	stepConfirm = "confirm_email"
)

// render writes a page that nothing but itself may script, style, frame or
// post to.
func (p *Provider) render(w http.ResponseWriter, r *http.Request, status int, v view) {
	v.L = p.Messages.For(r.Header.Get("Accept-Language"))
	v.Nonce = rand.Text()
	var body bytes.Buffer
	if err := page.ExecuteTemplate(&body, "page.html", v); err != nil {
		p.fail(w, r, err)
		return
	}
	header := w.Header()
	header.Set("Content-Type", "text/html; charset=utf-8")
	header.Set("Content-Language", v.L.Language())
	// No form-action: it would also bar the redirect back to the app after a
	// post.
	header.Set("Content-Security-Policy", "default-src 'none'; style-src 'nonce-"+v.Nonce+"'; script-src 'nonce-"+v.Nonce+
		"'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'")
	// Not no-referrer, under which a browser posts with "Origin: null".
	header.Set("Referrer-Policy", "same-origin")
	header.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(body.Bytes())
}

// errorPage says, by the key of its message, why ward cannot go on.
func (p *Provider) errorPage(w http.ResponseWriter, r *http.Request, status int, key string) {
	p.render(w, r, status, view{Step: stepMessage, Error: p.Messages.For(r.Header.Get("Accept-Language")).T(key)})
}

// failPage logs an unexpected failure and says that something went wrong.
func (p *Provider) failPage(w http.ResponseWriter, r *http.Request, err error) {
	p.Logger.ErrorContext(r.Context(), "request failed", "path", r.URL.Path, "error", err)
	p.errorPage(w, r, http.StatusInternalServerError, "page/failed")
}
