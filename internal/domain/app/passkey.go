package app

import (
	"encoding/base64"
	"net/url"
	"slices"
	"strings"

	"github.com/luminyra/veto"
)

// Passkeys is where an app's users sign in with passkeys. The zero value is
// an app that does not take them.
type Passkeys struct {
	// RPID is the domain the passkeys belong to, such as example.com: they
	// work on its pages and its subdomains', and nowhere else.
	RPID string
	// Origins are where a passkey may be used from, when the operator names
	// them; see App.PasskeyOrigins.
	Origins []string
}

// androidOrigin prefixes the origin an Android app presents: the SHA-256 of
// its signing certificate, in unpadded base64url.
const androidOrigin = "android:apk-key-hash:"

// SetPasskeys lets users sign in to the app with passkeys of the domain
// rpID, from the origins: web origins on that domain or a subdomain, which
// replace the default ones of PasskeyOrigins, and Android apps as
// android:apk-key-hash:… , which come on top. An empty rpID turns passkeys
// off.
func (a *App) SetPasskeys(rpID string, origins []string) error {
	rpID = strings.ToLower(strings.TrimSpace(rpID))
	if rpID == "" {
		if len(origins) > 0 {
			return veto.Field("origins", origins, veto.NewRule("NEEDS_RP_ID", "need an rp_id",
				func([]string) bool { return false }))
		}
		a.passkeys = Passkeys{}
		return nil
	}
	if err := veto.All(
		veto.Field("rp_id", rpID, veto.MaxRunes(253), veto.NewRule("INVALID_RP_ID",
			"must be a domain such as example.com, without a scheme, port or path", isDomain)),
		veto.Field("origins", origins, veto.MaxItems[string](MaxOrigins)),
		veto.Each("origins", origins, func(s string) error { _, err := parsePasskeyOrigin(rpID, s); return err }),
	); err != nil {
		return err
	}
	parsed := make([]string, len(origins))
	for i, s := range origins {
		parsed[i], _ = parsePasskeyOrigin(rpID, s)
	}
	slices.Sort(parsed)
	a.passkeys = Passkeys{RPID: rpID, Origins: slices.Compact(parsed)}
	return nil
}

// Passkeys returns the app's settings as SetPasskeys took them.
func (a *App) Passkeys() Passkeys {
	return Passkeys{RPID: a.passkeys.RPID, Origins: slices.Clone(a.passkeys.Origins)}
}

// PasskeyOrigins are where a passkey of the app may be used from: the web
// origins the operator named, or else the app's allowed origins on the
// passkeys' domain, with https on the domain itself, which iOS apps present;
// and the Android apps the operator named.
func (a *App) PasskeyOrigins() []string {
	if a.passkeys.RPID == "" {
		return nil
	}
	var web, android []string
	for _, origin := range a.passkeys.Origins {
		if strings.HasPrefix(origin, androidOrigin) {
			android = append(android, origin)
		} else {
			web = append(web, origin)
		}
	}
	if len(web) == 0 {
		web = a.defaultPasskeyOrigins()
	}
	return append(web, android...)
}

// PasskeyOriginsWith adds ward's own origin to PasskeyOrigins when it is on
// the passkeys' domain, so that ward's login page may use them.
func (a *App) PasskeyOriginsWith(ward string) []string {
	origins := a.PasskeyOrigins()
	if own, err := parsePasskeyOrigin(a.passkeys.RPID, ward); a.passkeys.RPID != "" && err == nil && !slices.Contains(origins, own) {
		origins = append(origins, own)
	}
	return origins
}

func (a *App) defaultPasskeyOrigins() []string {
	origins := []string{"https://" + a.passkeys.RPID}
	for _, allowed := range a.allowedOrigins {
		if origin, err := parsePasskeyOrigin(a.passkeys.RPID, string(allowed)); err == nil && origin != origins[0] {
			origins = append(origins, origin)
		}
	}
	return origins
}

// isDomain reports whether s is a lowercase domain name that passkeys can
// belong to: localhost, or one with a dot that is no IP address.
func isDomain(s string) bool {
	if s == "localhost" {
		return true
	}
	labels := strings.Split(s, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if label == "" || len(label) > 63 || strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") ||
			strings.Trim(label, "abcdefghijklmnopqrstuvwxyz0123456789-") != "" {
			return false
		}
	}
	// A top-level domain is never a number, which also rules out IPv4.
	return strings.Trim(labels[len(labels)-1], "0123456789") != ""
}

// parsePasskeyOrigin accepts an Android app's origin, or a web origin on the
// domain rpID, and returns it as clients present it.
func parsePasskeyOrigin(rpID, s string) (string, error) {
	invalid := veto.Fail("INVALID_PASSKEY_ORIGIN", "must be an origin on the rp_id domain, or android:apk-key-hash:…")
	if hash, ok := strings.CutPrefix(s, androidOrigin); ok {
		if digest, err := base64.RawURLEncoding.DecodeString(hash); err != nil || len(digest) != 32 {
			return "", invalid
		}
		return s, nil
	}
	origin, err := ParseOrigin(s)
	if err != nil {
		return "", invalid
	}
	u, err := url.Parse(string(origin))
	if err != nil {
		return "", invalid
	}
	if host := u.Hostname(); host != rpID && !strings.HasSuffix(host, "."+rpID) {
		return "", invalid
	}
	return string(origin), nil
}
