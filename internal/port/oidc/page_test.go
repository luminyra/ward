package oidc

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The pages name the picture by its digest, and only that address is kept for
// long.
func TestPicture(t *testing.T) {
	p, _ := setup(t)
	body := do(p, httptest.NewRequest(http.MethodGet, p.issuer+authorizePath, nil)).Body.String()
	address := field(t, body, `<div class="wall"><img src`)
	sum := sha256.Sum256(picture)
	version, ok := strings.CutPrefix(address, p.issuer+picturePath+"?v=")
	if !ok || len(version) < 8 || !strings.HasPrefix(hex.EncodeToString(sum[:]), version) {
		t.Fatalf("the page's picture is at %q, want its digest %x", address, sum)
	}

	const kept, brief = "public, max-age=31536000, immutable", "public, max-age=300"
	for target, cache := range map[string]string{
		address:                        kept,
		p.issuer + picturePath:         brief,
		p.issuer + picturePath + "?v=": brief,
		p.issuer + picturePath + "?v=0123456789ab":   brief,
		p.issuer + picturePath + "?v=" + version[:4]: brief,
	} {
		w := do(p, httptest.NewRequest(http.MethodGet, target, nil))
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "image/webp" || !bytes.Equal(w.Body.Bytes(), picture) {
			t.Errorf("%s: %d %v, %d bytes", target, w.Code, w.Header(), w.Body.Len())
		}
		if got := w.Header().Get("Cache-Control"); got != cache {
			t.Errorf("%s: Cache-Control %q, want %q", target, got, cache)
		}
	}
}
