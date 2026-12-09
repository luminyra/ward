package secret

import (
	"encoding/base64"
	"strings"
	"testing"
)

func TestRandomCredentials(t *testing.T) {
	for _, tc := range []struct {
		prefix string
		size   int
		new    func() string
	}{
		{"wrt_", 32, NewRefreshToken},
		{"wsa_", 16, NewClientID},
		{"wss_", 32, NewClientSecret},
	} {
		token := tc.new()
		payload, ok := strings.CutPrefix(token, tc.prefix)
		decoded, err := base64.RawURLEncoding.Strict().DecodeString(payload)
		if !ok || err != nil || len(decoded) != tc.size || token == tc.new() {
			t.Fatalf("invalid opaque credential format for %s", tc.prefix)
		}
		digest := Digest(token)
		if !Matches(token, digest[:]) || Matches(tc.new(), digest[:]) || Matches(token, nil) {
			t.Fatal("digest comparison mishandled an opaque credential")
		}
	}
}
