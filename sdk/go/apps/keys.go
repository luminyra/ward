package apps

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"unicode/utf8"

	"github.com/luminyra/conf/stored"
)

// wardKey names the secret in what is sealed. It and WardKeyBinding must stay as
// they are: with others, what services have stored no longer opens.
const wardKey = "ward_key"

// WardKeyBinding is what the ward key of app is sealed with. The key goes to ward
// alone, whose address is in the service's configuration, so that there is
// nothing else to bind it to.
func WardKeyBinding(app string) string { return stored.Binding("ward", app) }

// SealWardKey seals one of the app's secret keys at ward for the service's
// database, and returns it with the hint that may be shown of it. Both are empty
// for an empty key. To seal it again after a rotation, use stored.Values.Reseal
// with [WardKeyBinding].
func SealWardKey(s stored.Sealer, app, key string) (sealed, hint string, err error) {
	if key == "" {
		return "", "", nil
	}
	v, err := stored.Seal(s, WardKeyBinding(app), nil, map[string]string{wardKey: key})
	return v.Sealed, v.Hints[wardKey], err
}

// OpenWardKey returns what SealWardKey sealed for app, empty for an empty text,
// or stored.ErrSealed.
func OpenWardKey(s stored.Sealer, app, sealed string) (string, error) {
	values, err := stored.Values{Sealed: sealed}.Secrets(s, WardKeyBinding(app))
	return values[wardKey], err
}

// IsWardKey reports whether key looks like a secret key of ward's, sk_ or rk_.
// Whether it is one of an app's, [Directory.CheckKey] asks ward.
func IsWardKey(key string) bool {
	return (strings.HasPrefix(key, "sk_") || strings.HasPrefix(key, "rk_")) && len(key) <= 256 &&
		!strings.ContainsFunc(key, func(r rune) bool { return r <= ' ' || r > '~' })
}

// KeyDigest returns what a service keeps of a key that it made for the backends
// of an app: its SHA-256, in hex. The key must be random and long, so that nobody
// finds it from that.
func KeyDigest(key string) string {
	sum := sha256.Sum256([]byte(key))
	return hex.EncodeToString(sum[:])
}

// IsKeyName reports whether name can be what an operator calls such a key: 1 to
// 64 characters, not all of them spaces and none a control character.
func IsKeyName(name string) bool {
	return strings.TrimSpace(name) != "" && utf8.ValidString(name) && utf8.RuneCountInString(name) <= 64 &&
		!strings.ContainsFunc(name, func(r rune) bool { return r < ' ' })
}
