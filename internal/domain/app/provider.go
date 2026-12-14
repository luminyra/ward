package app

import (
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

// Provider is an OpenID Provider, such as Google or Apple, that users of an
// app may sign in with on ward's login page.
type Provider struct {
	// ID names the provider in the app, such as google.
	ID string
	// Name is what the login page calls it.
	Name string
	// Issuer is the provider's, under which it serves its discovery document.
	Issuer   string
	ClientID string
	// ClientSecret authenticates ward to the provider. A provider that takes
	// a signed secret instead, as Apple does, has TeamID, KeyID and
	// PrivateKey: a PEM PKCS #8 P-256 key.
	ClientSecret string
	TeamID       string
	KeyID        string
	PrivateKey   string
}

var providerID = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,31}$`)

// Validate checks that ward could sign users in with the provider.
func (p Provider) Validate() error {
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
