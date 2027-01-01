package app

import (
	"slices"
	"strings"
	"time"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// App is the aggregate root.
type App struct {
	id uuid.UUID
	// poolID names the pool of users, which apps may share.
	poolID uuid.UUID
	// signUp is the kinds of identifier a new account may be made with.
	signIn       []Method
	signUp       []user.Kind
	admission    string
	usernames    user.UsernamePolicy
	passwords    user.PasswordPolicy
	accountRates AccountRates
	textRate     Rate
	sessionTimes session.Times
	codes        challenge.Policy
	deviceLogin  bool
	// deviceLoginLifetime is zero for the default.
	deviceLoginLifetime time.Duration
	name                string
	allowedOrigins      []Origin
	emailLinks          EmailLinks
	loginPolicy         session.LoginPolicy
	passkeys            Passkeys
	redirects           Redirects
	providers           []Provider
	pictureURL          PictureURL
	// icon is the Digest of its Icon, or empty.
	icon      string
	createdAt time.Time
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
	a := &App{id: id, poolID: id, signUp: signUpOf(id), signIn: []Method{Password}, createdAt: now}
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
func Restore(id uuid.UUID, name string, allowedOrigins []Origin, emailLinks EmailLinks, createdAt time.Time) *App {
	return &App{
		id: id, poolID: id, signUp: signUpOf(id), signIn: []Method{Password}, name: name, allowedOrigins: allowedOrigins,
		emailLinks: emailLinks, createdAt: createdAt,
	}
}

// JoinPool makes the app share the users of a pool. Call it on a new app, or
// in repositories when restoring: an app does not move once it has users.
func (a *App) JoinPool(poolID uuid.UUID) { a.poolID = poolID }

// SetSignUp replaces the kinds of identifier a new account may be made with;
// none closes sign-up, leaving accounts to the operator.
// It does not stop anyone signing in with what they have. Each kind needs a
// sign-in method that can sign it up: a phone number the code method, and a
// username the password method. The console takes none.
func (a *App) SetSignUp(kinds []user.Kind) error {
	if a.id == ConsoleID && len(kinds) > 0 {
		return veto.Field("identifiers", kinds, func([]user.Kind) error {
			return veto.Fail("CONSOLE_SIGN_UP", "must stay empty: the console's administrators create its accounts")
		})
	}
	if err := user.ValidateKinds(kinds); err != nil {
		return err
	}
	if err := veto.Field("identifiers", kinds, signUpNeeds(a.signIn)); err != nil {
		return err
	}
	a.signUp = slices.Clone(kinds)
	return nil
}

// SignsUp reports whether a new account may be made with the kind.
func (a *App) SignsUp(kind user.Kind) bool { return slices.Contains(a.signUp, kind) }

// Method is a way to sign in.
type Method string

const (
	// Password is an identifier with the account's password.
	Password Method = "password"
	// Code is a one-time code mailed or texted to the account, which also
	// makes an account for a new address or number that the app signs up.
	Code Method = "code"
)

// Methods lists every Method.
var Methods = []Method{Password, Code}

// signUpNeeds requires that accounts of every kind can be signed up by one
// of the methods.
func signUpNeeds(methods []Method) veto.Rule[[]user.Kind] {
	return veto.NewRule("SIGN_UP_NEEDS_METHOD", "sign-up by phone number needs the code method, and by username the password method",
		func(kinds []user.Kind) bool {
			for _, kind := range kinds {
				if kind == user.PhoneKind && !slices.Contains(methods, Code) || kind == user.UsernameKind && !slices.Contains(methods, Password) {
					return false
				}
			}
			return true
		})
}

// SetSignIn replaces the ways users may sign in to the app. They must include
// the methods that its sign-up needs, as SetSignUp describes.
func (a *App) SetSignIn(methods []Method) error {
	if err := veto.All(
		veto.Field("methods", methods, veto.MinItems[Method](1), veto.MaxItems[Method](len(Methods))),
		veto.Each("methods", methods, veto.OneOf(Methods...)),
		veto.Field("methods", methods, veto.NewRule("DUPLICATE_METHOD", "must not repeat a method", func(m []Method) bool {
			return len(slices.Compact(slices.Sorted(slices.Values(m)))) == len(m)
		})),
	); err != nil {
		return err
	}
	if err := signUpNeeds(methods)(a.signUp); err != nil {
		return veto.Field("methods", a.signUp, signUpNeeds(methods))
	}
	a.signIn = slices.Clone(methods)
	return nil
}

// SignsIn reports whether users may sign in to the app by the method.
func (a *App) SignsIn(m Method) bool { return slices.Contains(a.signIn, m) }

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

// SetUsernamePolicy replaces how the app's users may choose usernames, and with
// it that of its pool, in which usernames are unique.
func (a *App) SetUsernamePolicy(p user.UsernamePolicy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	a.usernames = p.Normalized()
	return nil
}

// UsernamePolicy is how the users of the app's pool may choose usernames.
func (a *App) UsernamePolicy() user.UsernamePolicy {
	p := a.usernames
	p.Reserved = slices.Clone(p.Reserved)
	return p
}

// SetPasswordPolicy replaces what the app's users must choose their passwords
// by, and with it that of its pool: a user has one password in all its apps.
func (a *App) SetPasswordPolicy(p user.PasswordPolicy) error {
	if err := p.Validate(); err != nil {
		return err
	}
	a.passwords = p.Normalized()
	return nil
}

// PasswordPolicy is what the users of the app's pool must choose their
// passwords by.
func (a *App) PasswordPolicy() user.PasswordPolicy { return a.passwords.Normalized() }

// SetDeviceLogin says whether users may sign in on a device by approving it on
// another one where they are signed in.
func (a *App) SetDeviceLogin(on bool) { a.deviceLogin = on }

// DeviceLogin reports whether users may sign in that way.
func (a *App) DeviceLogin() bool { return a.deviceLogin }

func (a *App) ID() uuid.UUID            { return a.id }
func (a *App) PoolID() uuid.UUID        { return a.poolID }
func (a *App) SignIn() []Method         { return slices.Clone(a.signIn) }
func (a *App) SignUp() []user.Kind      { return slices.Clone(a.signUp) }
func (a *App) Name() string             { return a.name }
func (a *App) AllowedOrigins() []Origin { return slices.Clone(a.allowedOrigins) }
func (a *App) EmailLinks() EmailLinks   { return a.emailLinks }
func (a *App) LoginPolicy() session.LoginPolicy {
	p := a.loginPolicy
	p.Rules = slices.Clone(p.Rules)
	return p
}
func (a *App) CreatedAt() time.Time { return a.createdAt }
