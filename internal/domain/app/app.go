package app

import (
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// App is the aggregate root.
type App struct {
	id uuid.UUID
	// poolID names the pool of users, which apps may share.
	poolID uuid.UUID
	// signUp is the kinds of identifier a new account may be made with.
	signUp         []user.Kind
	name           string
	allowedOrigins []Origin
	emailLinks     EmailLinks
	webhook        Webhook
	loginPolicy    session.LoginPolicy
	createdAt      time.Time
}

// ParseID reads an app ID as clients send it. A malformed ID names no app,
// so it reports ErrNotFound.
func ParseID(s string) (uuid.UUID, error) {
	id, err := uuid.Parse(s)
	if err != nil {
		return uuid.UUID{}, ErrNotFound
	}
	return id, nil
}

// New creates an app with no allowed origins, a pool of users of its own,
// and sign-up by email address. Clients use the ID as the public app ID, so
// the caller passes a fresh random one.
func New(id uuid.UUID, name string, now time.Time) (*App, error) {
	a := &App{id: id, poolID: id, signUp: []user.Kind{user.EmailKind}, createdAt: now}
	if err := a.Rename(name); err != nil {
		return nil, err
	}
	return a, nil
}

// Rename sets the name that the app's emails show.
func (a *App) Rename(name string) error {
	name = strings.TrimSpace(name)
	if err := veto.Field("name", name, veto.Required, veto.MaxRunes(100)); err != nil {
		return err
	}
	a.name = name
	return nil
}

// Restore rebuilds a stored app without validating it. Only repositories
// call it.
func Restore(id uuid.UUID, name string, allowedOrigins []Origin, emailLinks EmailLinks, webhook Webhook, createdAt time.Time) *App {
	return &App{
		id: id, poolID: id, signUp: []user.Kind{user.EmailKind}, name: name, allowedOrigins: allowedOrigins,
		emailLinks: emailLinks, webhook: webhook, createdAt: createdAt,
	}
}

// JoinPool makes the app share the users of a pool. Call it on a new app, or
// in repositories when restoring: an app does not move once it has users.
func (a *App) JoinPool(poolID uuid.UUID) { a.poolID = poolID }

// SetSignUp replaces the kinds of identifier a new account may be made with.
// It does not stop anyone signing in with what they have.
func (a *App) SetSignUp(kinds []user.Kind) error {
	if err := user.ValidateKinds(kinds); err != nil {
		return err
	}
	a.signUp = slices.Clone(kinds)
	return nil
}

// SignsUp reports whether a new account may be made with the kind.
func (a *App) SignsUp(kind user.Kind) bool { return slices.Contains(a.signUp, kind) }

// SetAllowedOrigins replaces the browser origins that may call ward for this
// app. Duplicates after normalization collapse into one.
func (a *App) SetAllowedOrigins(origins []string) error {
	if err := veto.All(
		veto.Field("allowed_origins", origins, veto.MaxItems[string](MaxOrigins)),
		veto.Each("allowed_origins", origins, func(s string) error { _, err := ParseOrigin(s); return err }),
	); err != nil {
		return err
	}
	parsed := make([]Origin, len(origins))
	for i, s := range origins {
		parsed[i], _ = ParseOrigin(s)
	}
	slices.Sort(parsed)
	a.allowedOrigins = slices.Compact(parsed)
	return nil
}

// SetEmailLinks replaces the pages the app's emails point to. Empty strings
// clear them.
func (a *App) SetEmailLinks(verifyEmail, resetPassword, changeEmail string) error {
	link := func(s string) error { _, err := ParseLink(s); return err }
	if err := veto.All(
		veto.Field("verify_email_url", verifyEmail, link),
		veto.Field("reset_password_url", resetPassword, link),
		veto.Field("change_email_url", changeEmail, link),
	); err != nil {
		return err
	}
	verify, _ := ParseLink(verifyEmail)
	reset, _ := ParseLink(resetPassword)
	change, _ := ParseLink(changeEmail)
	a.emailLinks = EmailLinks{VerifyEmail: verify, ResetPassword: reset, ChangeEmail: change}
	return nil
}

// SetLoginPolicy replaces what a sign-in does to the user's other sessions;
// see session.LoginPolicy.Admit. Repositories restore a stored policy with
// it too.
func (a *App) SetLoginPolicy(p session.LoginPolicy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	a.loginPolicy = p.Normalized()
	return nil
}

func (a *App) ID() uuid.UUID            { return a.id }
func (a *App) PoolID() uuid.UUID        { return a.poolID }
func (a *App) SignUp() []user.Kind      { return slices.Clone(a.signUp) }
func (a *App) Name() string             { return a.name }
func (a *App) AllowedOrigins() []Origin { return slices.Clone(a.allowedOrigins) }
func (a *App) EmailLinks() EmailLinks   { return a.emailLinks }
func (a *App) Webhook() Webhook         { return a.webhook }
func (a *App) LoginPolicy() session.LoginPolicy {
	p := a.loginPolicy
	p.Rules = slices.Clone(p.Rules)
	return p
}
func (a *App) CreatedAt() time.Time { return a.createdAt }
