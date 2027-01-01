package sessions_test

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/luminyra/ward/internal/application/sessions"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/identity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestSignInWithIdentity(t *testing.T) {
	f := setup(now)
	ada := identity.External{Provider: "google", Issuer: "https://accounts.google.com", Subject: "ada", Email: "ada@example.test", EmailVerified: true, Name: "Ada"}
	signIn := func(e identity.External) (sessions.Tokens, error) {
		return f.service.SignInWithIdentity(t.Context(), sessions.IdentityCredentials{AppID: appID, Identity: e})
	}
	if _, err := f.service.SignInWithIdentity(t.Context(), sessions.IdentityCredentials{AppID: appID, Identity: ada, ExistingOnly: true}); !errors.Is(err, sessions.ErrNotLinked) {
		t.Fatalf("made an account while connecting: %v", err)
	}
	tokens, err := signIn(ada)
	if err != nil || tokens.AccessToken == "" {
		t.Fatalf("got %+v, %v", tokens, err)
	}
	if got := f.history.kinds(); !slices.Equal(got, []activity.Kind{activity.Registered, activity.SignedIn}) {
		t.Fatalf("recorded %v", got)
	}
	if _, err := signIn(ada); err != nil || len(f.users) != 1 {
		t.Fatalf("again: %v, %d users", err, len(f.users))
	}

	// An account that has the address is not given to the identity, nor is one
	// made for an address the provider does not vouch for.
	f.users.add("grace@example.test", "hashed:correct horse battery", user.Active)
	for name, e := range map[string]identity.External{
		"a taken address": {Issuer: ada.Issuer, Subject: "grace", Email: "grace@example.test", EmailVerified: true},
		"unverified":      {Issuer: ada.Issuer, Subject: "eve", Email: "eve@example.test"},
		"no address":      {Issuer: ada.Issuer, Subject: "eve", EmailVerified: true},
	} {
		if _, err := signIn(e); !errors.Is(err, sessions.ErrNotLinked) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if len(f.links.Identities) != 1 {
		t.Fatalf("linked %d identities", len(f.links.Identities))
	}

	for _, held := range f.users {
		held.Disable(user.Disabling{})
	}
	_, err = signIn(ada)
	if _, ok := errors.AsType[*session.DisabledError](err); !ok {
		t.Errorf("a disabled account: %v", err)
	}
	f.links.Err = errors.New("database down")
	if _, err := signIn(ada); !errors.Is(err, f.links.Err) {
		t.Errorf("got %v", err)
	}
}

// A new account takes the picture of whom signed in, as it takes the name,
// and one that exists keeps what it has.
func TestPictureOfAProvider(t *testing.T) {
	f := setup(now)
	e := identity.External{
		Provider: "google", Issuer: "https://accounts.google.com", Subject: "ada", Email: "ada@example.test", EmailVerified: true,
		Name: "a\x00b", Picture: "https://photos.example.test/ada=s96-c",
	}
	signIn := func() *user.User {
		t.Helper()
		if _, err := f.service.SignInWithIdentity(t.Context(), sessions.IdentityCredentials{AppID: appID, Identity: e}); err != nil {
			t.Fatal(err)
		}
		found, err := identity.Find(t.Context(), f.links, appID, e)
		if err != nil {
			t.Fatal(err)
		}
		return f.users[found.UserID]
	}
	ada := signIn()
	if string(ada.Picture()) != e.Picture || ada.DisplayName() != "" {
		t.Fatalf("got %q of %q", ada.Picture(), ada.DisplayName())
	}
	ada.SetPicture("")
	if signIn().Picture() != "" {
		t.Fatal("a later sign-in brought the picture back")
	}
	// One that ward cannot keep is left out.
	e.Subject, e.Email, e.Picture = "bob", "bob@example.test", "http://photos.example.test/bob"
	if bob := signIn(); bob.Picture() != "" {
		t.Fatalf("got %q", bob.Picture())
	}
}

func TestWeChatIdentities(t *testing.T) {
	f := setup(now)
	wechat := app.Provider{ID: "wechat", Name: "WeChat", Kind: app.WeChat, WeChat: app.WeChatApps{
		Open: app.WeChatApp{AppID: "wxopen", Secret: "s"}, MP: app.WeChatApp{AppID: "wxmp", Secret: "m"},
	}}
	f.providers = []app.Provider{wechat}
	byQR := identity.NewWeChat("wechat", app.WeChatIssuer, identity.WeChat{AppID: "wxopen", OpenID: "o-open", UnionID: "u-ada"}, "Ada")
	signIn := func(e identity.External) (sessions.Tokens, error) {
		return f.service.SignInWithIdentity(t.Context(), sessions.IdentityCredentials{AppID: appID, Identity: e})
	}
	signUp := func(e identity.External) (sessions.Tokens, error) {
		return f.service.SignUpWithIdentity(t.Context(), sessions.IdentityCredentials{AppID: appID, Identity: e})
	}

	// WeChat gives no address, so no account is made unasked, and none is
	// made asked while the provider makes none.
	if _, err := signIn(byQR); !errors.Is(err, sessions.ErrNotLinked) {
		t.Fatalf("made an account: %v", err)
	}
	if _, err := signUp(byQR); !errors.Is(err, sessions.ErrNotLinked) {
		t.Fatalf("made an account without sign_up: %v", err)
	}
	f.providers[0].WeChat.SignUp = true
	if _, err := signUp(identity.External{Provider: "google", Issuer: "https://accounts.google.com", Subject: "x"}); !errors.Is(err, sessions.ErrNotLinked) {
		t.Fatalf("made an account of another provider: %v", err)
	}
	tokens, err := signUp(byQR)
	if err != nil || tokens.AccessToken == "" || len(f.users) != 1 {
		t.Fatalf("got %+v, %v", tokens, err)
	}
	var made *user.User
	for _, u := range f.users {
		made = u
	}
	if made.UsernameChosenAt() != nil {
		t.Fatal("the made-up username counts as the user's choice")
	}
	if !strings.HasPrefix(made.Username(), "wx_") || made.HasPassword() || !made.Email().IsZero() || made.DisplayName() != "Ada" {
		t.Fatalf("made %s %q", made.Username(), made.DisplayName())
	}
	// Asking again signs in the same account.
	if _, err := signUp(byQR); err != nil || len(f.users) != 1 {
		t.Fatalf("again: %v, %d users", err, len(f.users))
	}

	// The Official Account signs in to the same account by the unionid, and
	// its openid is kept.
	inWeChat := identity.NewWeChat("wechat", app.WeChatIssuer, identity.WeChat{AppID: "wxmp", OpenID: "o-mp", UnionID: "u-ada"}, "")
	if _, err := signIn(inWeChat); err != nil {
		t.Fatal(err)
	}
	var linked identity.Identity
	for _, i := range f.links.Identities {
		linked = i
	}
	if len(f.links.Identities) != 1 || linked.UserID != made.ID() || linked.OpenIDs["wxopen"] != "o-open" || linked.OpenIDs["wxmp"] != "o-mp" ||
		linked.UnionID() != "u-ada" {
		t.Fatalf("linked %+v", f.links.Identities)
	}
	// So is a sign-in without the unionid, by the openid it has.
	noUnion := identity.NewWeChat("wechat", app.WeChatIssuer, identity.WeChat{AppID: "wxmp", OpenID: "o-mp"}, "")
	if _, err := signIn(noUnion); err != nil || len(f.users) != 1 {
		t.Fatalf("without a unionid: %v", err)
	}

	// One kept by an openid gains the unionid that WeChat gives later.
	grace := identity.NewWeChat("wechat", app.WeChatIssuer, identity.WeChat{AppID: "wxmp", OpenID: "o-grace"}, "")
	if _, err := signUp(grace); err != nil || len(f.users) != 2 {
		t.Fatalf("grace: %v", err)
	}
	grace = identity.NewWeChat("wechat", app.WeChatIssuer, identity.WeChat{AppID: "wxmp", OpenID: "o-grace", UnionID: "u-grace"}, "")
	if _, err := signIn(grace); err != nil {
		t.Fatal(err)
	}
	found, err := identity.Find(t.Context(), f.links, made.PoolID(), grace)
	if err != nil || found.Subject != "unionid:u-grace" {
		t.Fatalf("got %+v, %v", found, err)
	}
	// An openid of someone kept by another unionid is not theirs.
	impostor := identity.NewWeChat("wechat", app.WeChatIssuer, identity.WeChat{AppID: "wxmp", OpenID: "o-grace", UnionID: "u-mallory"}, "")
	if _, err := signIn(impostor); !errors.Is(err, identity.ErrTaken) {
		t.Fatalf("another unionid: %v", err)
	}
}
