package app

import (
	"crypto/rand"
	"encoding/base64"
	"net/netip"
	"net/url"
	"strings"

	"github.com/luminyra/veto"
)

// Webhook is where an app's backend hears of changes to its users. The zero
// Webhook is none.
type Webhook struct {
	URL string
	// Secret signs what is sent, in the whsec_ form of Standard Webhooks.
	Secret string
}

// secretPrefix marks a signing secret, whose bytes follow in base64.
const secretPrefix = "whsec_"

// SetWebhook replaces the app's webhook and returns it, with a secret made
// for it. An empty URL removes the webhook.
//
// The URL is https, or http to a host that only a private network can
// reach: loopback, a private address, a name without a dot, or one ending
// in .internal, .local or .svc.
func (a *App) SetWebhook(raw string) (Webhook, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		a.webhook = Webhook{}
		return a.webhook, nil
	}
	if err := veto.Field("url", raw, veto.NewRule("INVALID_URL",
		"must be an https URL, or an http one on a private network", IsEndpointURL)); err != nil {
		return Webhook{}, err
	}
	var key [32]byte
	rand.Read(key[:])
	a.webhook = Webhook{URL: raw, Secret: secretPrefix + base64.StdEncoding.EncodeToString(key[:])}
	return a.webhook, nil
}

// Key returns the bytes that sign what is sent to the webhook.
func (w Webhook) Key() ([]byte, error) {
	return base64.StdEncoding.DecodeString(strings.TrimPrefix(w.Secret, secretPrefix))
}

// IsEndpointURL reports whether ward may send signed requests to raw: an
// https URL, or an http one to a private network, as SetWebhook describes,
// without credentials or a fragment.
func IsEndpointURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || len(raw) > maxLinkLength || u.Opaque != "" || u.User != nil || u.Hostname() == "" || u.Fragment != "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && isPrivate(strings.ToLower(u.Hostname()))
}

func isPrivate(host string) bool {
	if ip, err := netip.ParseAddr(host); err == nil {
		return ip.IsLoopback() || ip.IsPrivate()
	}
	name := strings.TrimSuffix(host, ".")
	if !strings.Contains(name, ".") {
		return true
	}
	for _, suffix := range []string{".internal", ".local", ".svc"} {
		if strings.HasSuffix(name, suffix) {
			return true
		}
	}
	return false
}
