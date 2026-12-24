package app

import (
	"cmp"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"github.com/luminyra/veto"
)

// MaxProviders is how many providers an app may sign users in with.
const MaxProviders = 8

// ErrUnknownProvider reports that the app signs no one in with such a
// provider.
var ErrUnknownProvider = errors.New("app: unknown identity provider")

// The kinds of provider.
const (
	// OpenIDConnect is an OpenID Provider, such as Google or Apple: the kind
	// of a provider that names none.
	OpenIDConnect = "oidc"
	// WeChat is WeChat's OAuth 2.0 web sign-in, which speaks no OpenID
	// Connect.
	WeChat = "wechat"
)

// WeChatIssuer is the issuer of every WeChat provider, under which ward
// keeps the WeChat users it knows, so that the website app and the Official
// Account of a WeChat Open Platform account name a person the same way.
const WeChatIssuer = "https://open.weixin.qq.com"

// The variants of a WeChat provider: which of its WeChat apps a sign-in uses.
const (
	// WeChatOpen is a website app of the WeChat Open Platform, which shows a
	// QR code that the user scans with WeChat (snsapi_login).
	WeChatOpen = "open"
	// WeChatMP is an Official Account, whose web authorization works inside
	// WeChat's own browser.
	WeChatMP = "mp"
)

// The scopes of an Official Account's web authorization.
const (
	// SNSAPIUserInfo asks the user, and tells their nickname and unionid.
	SNSAPIUserInfo = "snsapi_userinfo"
	// SNSAPIBase asks nothing and tells the openid, and the unionid only of
	// a user who has authorized before or follows the account.
	SNSAPIBase = "snsapi_base"
)

// Provider is a service that users of an app may sign in with on ward's
// login page: an OpenID Provider, such as Google or Apple, or WeChat.
type Provider struct {
	// ID names the provider in the app, such as google.
	ID string
	// Name is what the login page calls it.
	Name string
	// Kind is OpenIDConnect or WeChat; empty is OpenIDConnect.
	Kind string
	// Issuer is the provider's, under which it serves its discovery
	// document. That of WeChat is WeChatIssuer.
	Issuer   string
	ClientID string
	// ClientSecret authenticates ward to the provider. A provider that takes
	// a signed secret instead, as Apple does, has TeamID, KeyID and
	// PrivateKey: a PEM PKCS #8 P-256 key.
	ClientSecret string
	TeamID       string
	KeyID        string
	PrivateKey   string
	// WeChat holds the WeChat apps of a provider of that kind.
	WeChat WeChatApps
	// TakePicture gives an account made at a sign-in with the provider the
	// picture that the provider tells.
	TakePicture bool
}

// WeChatApps are the WeChat apps a WeChat provider signs in with: a website
// app, an Official Account, or both, which should then belong to one WeChat
// Open Platform account, so that WeChat gives both a person's unionid.
type WeChatApps struct {
	// Open is the website app, and MP the Official Account.
	Open, MP WeChatApp
	// MPScope is the Official Account's scope, SNSAPIUserInfo or SNSAPIBase.
	MPScope string
	// SignUp lets the login page make a new account for a WeChat user whom
	// no account knows, without an address, when the user asks for one.
	SignUp bool
}

// WeChatApp is an app of WeChat's: its AppID and AppSecret.
type WeChatApp struct{ AppID, Secret string }

// Configured reports whether the app is there.
func (w WeChatApp) Configured() bool { return w.AppID != "" }

// IsWeChat reports a provider of the WeChat kind.
func (p Provider) IsWeChat() bool { return p.Kind == WeChat }

// WeChatVariant is the WeChat app that a browser signs in with: the Official
// Account inside WeChat's own browser, the website app's QR code elsewhere,
// or "" when the provider has none that works there: WeChat lets an Official
// Account sign in only inside WeChat, and a QR code is no use on the phone
// that would scan it.
func (p Provider) WeChatVariant(inWeChat bool) string {
	switch {
	case !p.IsWeChat():
		return ""
	case inWeChat && p.WeChat.MP.Configured():
		return WeChatMP
	case !inWeChat && p.WeChat.Open.Configured():
		return WeChatOpen
	default:
		return ""
	}
}

// WeChatApp returns the WeChat app of the variant.
func (p Provider) WeChatApp(variant string) (WeChatApp, bool) {
	switch {
	case variant == WeChatOpen && p.WeChat.Open.Configured():
		return p.WeChat.Open, true
	case variant == WeChatMP && p.WeChat.MP.Configured():
		return p.WeChat.MP, true
	default:
		return WeChatApp{}, false
	}
}

// SignsUpWithoutAddress reports a provider whose users may ask for an account
// that has no address, which WeChat gives none of.
func (p Provider) SignsUpWithoutAddress() bool { return p.IsWeChat() && p.WeChat.SignUp }

// weChatAppID is what WeChat's AppIDs look like, wx and 16 hexadecimal
// digits, and what fakes of WeChat may use.
var weChatAppID = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

var providerID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Validate checks that ward could sign users in with the provider.
func (p Provider) Validate() error {
	switch p.Kind {
	case WeChat:
		return p.validateWeChat()
	case "", OpenIDConnect:
	default:
		return veto.Field("kind", p.Kind, veto.NewRule("KIND", "must be oidc or wechat", func(string) bool { return false }))
	}
	signed := p.PrivateKey != "" || p.TeamID != "" || p.KeyID != ""
	rules := []error{
		veto.Field("id", p.ID, veto.NewRule("PROVIDER_ID", "must be up to 32 lowercase letters, digits or hyphens", providerID.MatchString)),
		veto.Field("name", p.Name, veto.Required, veto.MaxRunes(40), veto.Printable),
		veto.Field("issuer", p.Issuer, veto.NewRule("ISSUER", "must be an https URL, or an http one on a private network", isIssuer)),
		veto.Field("client_id", p.ClientID, veto.Required, veto.MaxRunes(255)),
	}
	if !signed {
		return veto.All(append(rules, veto.Field("client_secret", p.ClientSecret, veto.Required, veto.MaxRunes(1024)))...)
	}
	return veto.All(append(rules,
		veto.Field("client_secret", p.ClientSecret, veto.NewRule("SECRET_AND_KEY", "must be empty with a private_key", func(s string) bool { return s == "" })),
		veto.Field("team_id", p.TeamID, veto.Required, veto.MaxRunes(64)),
		veto.Field("key_id", p.KeyID, veto.Required, veto.MaxRunes(64)),
		veto.Field("private_key", p.PrivateKey, veto.Required, veto.NewRule("PRIVATE_KEY", "must be a PEM PKCS #8 P-256 key", func(s string) bool {
			_, err := ParseSigningKey(s)
			return err == nil
		})),
	)...)
}

// validateWeChat checks a provider of the WeChat kind, which has no issuer
// or client of its own but one or two WeChat apps.
func (p Provider) validateWeChat() error {
	empty := veto.NewRule("WECHAT", "must be empty for a WeChat provider", func(s string) bool { return s == "" })
	rules := []error{
		veto.Field("id", p.ID, veto.NewRule("PROVIDER_ID", "must be up to 32 lowercase letters, digits or hyphens", providerID.MatchString)),
		veto.Field("name", p.Name, veto.Required, veto.MaxRunes(40), veto.Printable),
		veto.Field("issuer", p.Issuer, veto.NewRule("WECHAT_ISSUER", "must be empty or "+WeChatIssuer+" for a WeChat provider",
			func(s string) bool { return s == WeChatIssuer })),
		veto.Field("client_id", p.ClientID, empty),
		veto.Field("client_secret", p.ClientSecret, empty),
		veto.Field("team_id", p.TeamID, empty),
		veto.Field("key_id", p.KeyID, empty),
		veto.Field("private_key", p.PrivateKey, empty),
		veto.Field("wechat.mp_scope", p.WeChat.MPScope, veto.NewRule("MP_SCOPE", "must be snsapi_userinfo or snsapi_base",
			func(s string) bool { return s == SNSAPIUserInfo || s == SNSAPIBase })),
	}
	if !p.WeChat.Open.Configured() && !p.WeChat.MP.Configured() {
		rules = append(rules, veto.Field("wechat.open_app_id", "", veto.NewRule("WECHAT_APP",
			"a WeChat provider needs a website app, an Official Account or both", func(string) bool { return false })))
	}
	for _, app := range []struct {
		name string
		w    WeChatApp
	}{{"open", p.WeChat.Open}, {"mp", p.WeChat.MP}} {
		name, w := app.name, app.w
		if !w.Configured() && w.Secret == "" {
			continue
		}
		rules = append(rules,
			veto.Field("wechat."+name+"_app_id", w.AppID, veto.NewRule("APP_ID", "must be the app's AppID, such as wx0123456789abcdef", weChatAppID.MatchString)),
			veto.Field("wechat."+name+"_secret", w.Secret, veto.Required, veto.MaxRunes(128)),
		)
	}
	return veto.All(rules...)
}

func isIssuer(s string) bool {
	u, err := url.Parse(s)
	return err == nil && u.RawQuery == "" && !strings.HasSuffix(s, "?") && IsEndpointURL(s)
}

// ParseSigningKey reads the private key that signs a provider's secret.
func ParseSigningKey(pemKey string) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode([]byte(strings.TrimSpace(pemKey)))
	if block == nil {
		return nil, errors.New("app: not a PEM block")
	}
	parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil, err
	}
	key, ok := parsed.(*ecdsa.PrivateKey)
	if !ok || key.Curve != elliptic.P256() {
		return nil, errors.New("app: not a P-256 key")
	}
	return key, nil
}

// SetProvider adds the provider, or replaces the one with its ID.
func (a *App) SetProvider(p Provider) error {
	p.Name = strings.TrimSpace(p.Name)
	if p.IsWeChat() {
		p.Issuer = cmp.Or(p.Issuer, WeChatIssuer)
		p.WeChat.MPScope = cmp.Or(p.WeChat.MPScope, SNSAPIUserInfo)
	}
	if err := p.Validate(); err != nil {
		return err
	}
	providers := slices.Clone(a.providers)
	if i := slices.IndexFunc(providers, func(held Provider) bool { return held.ID == p.ID }); i >= 0 {
		providers[i] = p
	} else {
		providers = append(providers, p)
	}
	if err := veto.Field("providers", providers, veto.MaxItems[Provider](MaxProviders)); err != nil {
		return err
	}
	a.providers = providers
	return nil
}

// RemoveProvider stops users signing in with the provider. It fails with
// ErrUnknownProvider if the app has none of the ID.
func (a *App) RemoveProvider(id string) error {
	if _, ok := a.Provider(id); !ok {
		return ErrUnknownProvider
	}
	a.providers = slices.DeleteFunc(slices.Clone(a.providers), func(p Provider) bool { return p.ID == id })
	return nil
}

// Providers lists what the app's users may sign in with, in the order added.
func (a *App) Providers() []Provider { return slices.Clone(a.providers) }

// Provider returns the app's provider with the ID.
func (a *App) Provider(id string) (Provider, bool) {
	i := slices.IndexFunc(a.providers, func(p Provider) bool { return p.ID == id })
	if i < 0 {
		return Provider{}, false
	}
	return a.providers[i], true
}
