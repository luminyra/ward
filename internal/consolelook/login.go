//go:build ignore

// login serves ward's real login pages for the look preview, with nobody's
// accounts behind them: mock.ts starts it, and sends it the requests of
// /oauth2/ with the preview's own address in X-Look-Origin.
//
// Any name and password sign in. To see the other steps, sign in as a name
// with "2fa" in it, for the second factor, or "temporary", for a password to
// replace. The password "wrong" and the code "000000" are turned down, a link's
// token "expired" is, and the cookie ward_link_<pool>=waiting has a GitHub user
// wait to be linked.
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/adapter/icon"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/application/codes"
	"github.com/luminyra/ward/internal/application/federation"
	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/passkey"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/internal/port/oidc"
	"github.com/luminyra/ward/internal/port/rpc"
	"github.com/luminyra/ward/pkg/clock"
)

// shopID is that of the mock's first app.
var shopID = uuid.MustParse("01a2a202-8d43-7a49-bd6d-8588e016ad4d")

// ward is the part of ward that the login pages call. What is left nil is not
// reached from them.
type ward struct {
	oidc.Apps
	oidc.SignIns
	oidc.Accounts
	oidc.Federation

	console, shop *app.App
	person        *session.Session
	icon          app.Icon
}

func (ward) Allow(string) bool { return true }

func (w ward) App(_ context.Context, id uuid.UUID) (*app.App, error) {
	switch id {
	case w.console.ID():
		return w.console, nil
	case w.shop.ID():
		return w.shop, nil
	}
	return nil, app.ErrNotFound
}

// CachedApp knows both apps: nothing here takes a lookup.
func (w ward) CachedApp(id uuid.UUID) (*app.App, bool) {
	a, err := w.App(context.Background(), id)
	return a, err == nil
}

// Image finds the shop's icon, and Stored too.
func (w ward) Image(_ context.Context, id uuid.UUID, digest string, size int) ([]byte, error) {
	if id != w.shop.ID() || digest != w.icon.Digest() {
		return nil, app.ErrNoIcon
	}
	return w.icon.Image(size), nil
}

func (w ward) Stored(ctx context.Context, id uuid.UUID, digest string, size int) ([]byte, error) {
	return w.Image(ctx, id, digest, size)
}

// book draws the icon: an open book on teal.
func book() app.Icon {
	const side = 512
	m := image.NewRGBA(image.Rect(0, 0, side, side))
	draw.Draw(m, m.Bounds(), image.NewUniform(color.RGBA{0x0f, 0x76, 0x6e, 0xff}), image.Point{}, draw.Src)
	for x := 96; x < 416; x++ {
		// Each page sinks towards the fold.
		sink := 40 - abs(x-256)/4
		if abs(x-256) > 8 {
			draw.Draw(m, image.Rect(x, 150+sink, x+1, 350+sink), image.White, image.Point{}, draw.Src)
		}
	}
	var file bytes.Buffer
	must(png.Encode(&file, m))
	made, err := icon.New().Make(context.Background(), file.Bytes())
	must(err)
	return made
}

func abs(n int) int { return max(n, -n) }

func (w ward) Login(_ context.Context, c sessions.Credentials) (sessions.Tokens, error) {
	switch {
	case c.Password == "wrong" || c.Password == "":
		return sessions.Tokens{}, session.ErrInvalidCredentials
	case strings.Contains(c.Identifier, "2fa"):
		return sessions.Tokens{SecondFactor: &sessions.SecondFactor{ChallengeID: uuid.NewV7()}}, nil
	case strings.Contains(c.Identifier, "temporary"):
		return sessions.Tokens{NewPassword: "look"}, nil
	}
	return sessions.Tokens{RefreshToken: "look"}, nil
}

func (ward) SendCode(context.Context, uuid.UUID, string) (codes.Sent, error) {
	return codes.Sent{ChallengeID: uuid.NewV7()}, nil
}

func (ward) code(code string) (sessions.Tokens, error) {
	if code == "000000" {
		return sessions.Tokens{}, challenge.ErrInvalidCode
	}
	return sessions.Tokens{RefreshToken: "look"}, nil
}

func (w ward) SignInWithCode(_ context.Context, c sessions.CodeCredentials) (sessions.Tokens, error) {
	return w.code(c.Code)
}

func (w ward) VerifyFactor(_ context.Context, c sessions.FactorCredentials) (sessions.Tokens, error) {
	return w.code(c.Code)
}

func (ward) BeginPasskey(context.Context, uuid.UUID) (passkey.Request, error) {
	return passkey.Request{}, session.ErrInvalidCredentials
}

func (w ward) SignOn(_ context.Context, _ *app.App, token string) (*session.Session, error) {
	if token == "" {
		return nil, session.ErrInvalidToken
	}
	return w.person, nil
}

func (w ward) FindSignOn(ctx context.Context, a *app.App, token string) (*session.Session, error) {
	return w.SignOn(ctx, a, token)
}

func (w ward) ReplaceSignOn(context.Context, *app.App, string, string) (*session.Session, error) {
	return w.person, nil
}

func (ward) SignOut(context.Context, *app.App, string) error       { return nil }
func (ward) SignOutOf(context.Context, uuid.UUID, uuid.UUID) error { return nil }

// Authorize returns the nonce as the code, which mock.ts makes the ID token of.
func (ward) Authorize(_ context.Context, _ *session.Session, a sessions.Authorization) (string, error) {
	return base64.RawURLEncoding.EncodeToString([]byte("look:" + a.Nonce)), nil
}

func link(token string) error {
	if token == "expired" {
		return user.ErrInvalidLinkToken
	}
	return nil
}

func (ward) Register(context.Context, accounts.Registration) error            { return nil }
func (ward) RequestPasswordReset(context.Context, uuid.UUID, string) error    { return nil }
func (ward) ResendVerificationEmail(context.Context, uuid.UUID, string) error { return nil }
func (ward) ResetPassword(_ context.Context, r accounts.PasswordReset) error  { return link(r.Token) }
func (ward) VerifyEmail(_ context.Context, v accounts.EmailVerification) error {
	return link(v.Token)
}
func (ward) ConfirmEmailChange(_ context.Context, _ uuid.UUID, token string) error {
	return link(token)
}
func (ward) Handle(context.Context, uuid.UUID) (string, error) { return "linxia@example.com", nil }
func (ward) LinkIdentity(context.Context, uuid.UUID, uuid.UUID, identity.External) error {
	return nil
}

func (ward) Begin(_ context.Context, start federation.Start) (string, string, error) {
	return "/oauth2/callback?state=look", "look", nil
}

func (ward) Held(_ context.Context, token string) (*identity.Flow, error) {
	if token != "waiting" {
		return nil, identity.ErrNoFlow
	}
	return &identity.Flow{Provider: "github", External: &identity.External{Issuer: "https://github.example.com", Subject: "583231", Email: "yanqiu.zhou@example.com"}}, nil
}

// LogoutHint takes the mock's unsigned ID tokens at their word.
func (w ward) LogoutHint(_ context.Context, token string) (session.Identity, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return session.Identity{}, session.ErrInvalidAccessToken
	}
	return session.Identity{AppID: w.console.ID(), UserID: w.person.UserID(), SessionID: w.person.ID()}, nil
}

func (w ward) Hint(ctx context.Context, token string, _ time.Duration) (session.Identity, error) {
	return w.LogoutHint(ctx, token)
}

func must(err error) {
	if err != nil {
		log.Fatal(err)
	}
}

func provider(origin string) http.Handler {
	now := time.Now()
	console, err := app.NewConsole(app.ConsoleID, now)
	must(err)
	must(console.SetRedirects(app.Redirects{URIs: []string{origin + "/"}, PostLogoutURIs: []string{origin + "/"}}))
	shop, err := app.New(shopID, "山隅书店", now)
	must(err)
	must(shop.SetSignIn([]app.Method{app.Password, app.Code}))
	must(shop.SetSignUp([]user.Kind{user.EmailKind, user.UsernameKind}))
	must(shop.SetRedirects(app.Redirects{URIs: []string{"https://shop.example.com/callback"}}))
	for id, name := range map[string]string{"github": "GitHub", "staff": "员工统一登录"} {
		must(shop.SetProvider(app.Provider{ID: id, Name: name, Issuer: "https://" + id + ".example.com", ClientID: "ward", ClientSecret: "look"}))
	}
	drawn := book()
	shop.SetIcon(drawn.Digest())
	person, _ := session.Start(uuid.NewV7(), console.ID(), uuid.NewV7(), now, session.Policy{Idle: 24 * time.Hour, Lifetime: 24 * time.Hour})
	messages, err := rpc.Translations()
	must(err)
	w := ward{console: console, shop: shop, person: person, icon: drawn}
	// As the mock's config.json has it.
	domain := ""
	if u, err := url.Parse(origin); err == nil && strings.HasSuffix(u.Hostname(), ".look.test") {
		domain = "look.test"
	}
	p, err := oidc.New(oidc.Config{
		Issuer: origin, LookDomain: domain, Apps: w, SignIns: w, Accounts: w, Federation: w, Hints: w, Icons: w, PublicKeys: []byte(`{"keys":[]}`),
		Lifetime: 24 * time.Hour, Messages: messages, Clients: w, Clock: clock.System{}, Logger: slog.Default(),
	})
	must(err)
	mux := http.NewServeMux()
	for pattern, handler := range p.Handlers() {
		mux.Handle(pattern, handler)
	}
	return mux
}

func main() {
	var providers sync.Map
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	must(err)
	// mock.ts reads the address, and closes the input when it is done.
	fmt.Println(listener.Addr())
	go func() {
		_, _ = io.Copy(io.Discard, os.Stdin)
		os.Exit(0)
	}()
	must(http.Serve(listener, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("X-Look-Origin")
		at, ok := providers.Load(origin)
		if !ok {
			at, _ = providers.LoadOrStore(origin, provider(origin))
		}
		at.(http.Handler).ServeHTTP(w, r)
	})))
}
