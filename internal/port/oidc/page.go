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

// The lock and key on the sign-in pages. The URL names the published bytes.
const (
	pictureOrigin = "https://images.luminyra.dev"
	pictureDigest = "129ead6d5c50c3b2c0938a62732306be215399e9fe63d118c26bfa4c82621dbd"
	pictureURL    = pictureOrigin + "/luminyra/assets/sha256/" + pictureDigest + ".webp?v=1"
)

var page = template.Must(template.ParseFS(templates, "templates/*.html"))

// view is what a page shows. Step picks its content.
type view struct {
	Step string
	// Title is the key of the page's heading, or "" for signing in.
	Title string
	// App names the app being signed in to or out of, and AppID is its ID.
	App, AppID string
	// Action is where the page's forms post.
	Action      string
	Identifier  string
	ChallengeID string
	// The ways the app signs in.
	Password, Code, Passkey bool
	// SignUpURL and ForgotURL lead to the pages of those, and BackURL to the
	// login page; each is "" when there is none to offer.
	SignUpURL, ForgotURL, BackURL string
	// ReturnsTo is the host the browser goes back to once signed in, or "".
	ReturnsTo string
	// Closed reports that the app makes no new accounts.
	Closed     bool
	InviteOnly bool
	// ContinueURL leads on to the app.
	ContinueURL string
	// IdentifierLabel is the key of what to sign up with.
	IdentifierLabel string
	// Providers are those the app signs in with, and Linking is who waits to be
	// linked to the account signed in to, if anyone.
	Providers []choice
	Linking   *linking
	// Provider names the one a page asks about, or the one the user signs in in
	// order to connect.
	Provider choice
	// UserID is the account that a question about connecting names, and Held
	// the identity that waits which it asks about, or nil when the user is yet
	// to choose one.
	UserID string
	Held   *heldIdentity
	// Client is the registered client that a question about consent names.
	Client *asking
	// Organizations are those that the user may have the client work for.
	Organizations []organizationChoice
	// Token is that of an email's link.
	Token string
	// Message says something, and Error that something went wrong.
	Message, Error words

	// L translates the page's own words, and Nonce admits its style and
	// script; Picture is the URL of picture; Look is what the page's menus
	// show; render sets them.
	L              *glot.Localizer `json:"-"`
	Nonce, Picture string          `json:"-"`
	Look           lookMenus       `json:"-"`
	// Mark stands for the app; nil on a page about none.
	Mark *appMark `json:"-"`
}

// choice is a provider to sign in with.
type choice struct{ ID, Name string }

// linking is an identity that waits for its account: whose, and the address
// its provider gave. SignUp offers a new account of it, as for WeChat.
type linking struct {
	ID, Name, Email string
	SignUp          bool
}

// heldIdentity is what a question says of the identity that waits, and the
// mark its answer comes back with.
type heldIdentity struct {
	Mark, Email, Name string
	// Verified reports that the provider vouches for Email.
	Verified bool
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
	stepConnect = "connect"
	stepConsent = "consent"
)

// render writes a page that nothing but itself may script, style, frame or
// post to.
func (p *Provider) render(w http.ResponseWriter, r *http.Request, status int, v view) {
	v.L = p.Messages.For(r.Header.Get("Accept-Language"))
	v.Nonce, v.Picture = rand.Text(), pictureURL
	menus, err := p.menus(r, v)
	if err != nil {
		p.fail(w, r, err)
		return
	}
	v.Look = menus
	v.Mark = p.mark(r.Context(), v.AppID, v.App)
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
	header.Set("Content-Security-Policy", "default-src 'none'; img-src 'self' "+pictureOrigin+"; style-src 'nonce-"+v.Nonce+"'; script-src 'nonce-"+v.Nonce+
		"'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'")
	// For what reads no frame-ancestors.
	header.Set("X-Frame-Options", "DENY")
	// Not no-referrer, under which a browser posts with "Origin: null".
	header.Set("Referrer-Policy", "same-origin")
	header.Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_, _ = w.Write(body.Bytes())
}

// picturePage keeps URLs issued by earlier Ward versions working.
func (p *Provider) picturePage(w http.ResponseWriter, r *http.Request) {
	cache := "public, max-age=300"
	if r.URL.Query().Get("v") == pictureDigest[:12] {
		cache = "public, max-age=31536000, immutable"
	}
	w.Header().Set("Cache-Control", cache)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	http.Redirect(w, r, pictureURL, http.StatusTemporaryRedirect)
}

// errorPage says, by the key of its message, why ward cannot go on.
func (p *Provider) errorPage(w http.ResponseWriter, r *http.Request, status int, key string) {
	p.render(w, r, status, view{Step: stepMessage, Error: p.say(key)})
}

// failPage logs an unexpected failure and says that something went wrong.
func (p *Provider) failPage(w http.ResponseWriter, r *http.Request, err error) {
	p.Logger.ErrorContext(r.Context(), "request failed", "path", r.URL.Path, "error", err)
	p.errorPage(w, r, http.StatusInternalServerError, "page/failed")
}
