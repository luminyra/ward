package oidc

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestPicture(t *testing.T) {
	p, _ := setup(t)
	body := do(p, httptest.NewRequest(http.MethodGet, p.issuer+authorizePath, nil)).Body.String()
	address := field(t, body, `<div class="wall"><img src`)
	const want = "https://images.luminyra.dev/luminyra/assets/sha256/129ead6d5c50c3b2c0938a62732306be215399e9fe63d118c26bfa4c82621dbd.webp?v=1"
	if address != want {
		t.Fatalf("the page's picture is at %q, want %q", address, want)
	}

	const kept, brief = "public, max-age=31536000, immutable", "public, max-age=300"
	for suffix, cache := range map[string]string{
		"":                brief,
		"?v=":             brief,
		"?v=0123456789ab": brief,
		"?v=129e":         brief,
		"?v=129ead6d5c50": kept,
	} {
		target := p.issuer + picturePath + suffix
		w := do(p, httptest.NewRequest(http.MethodGet, target, nil))
		if w.Code != http.StatusTemporaryRedirect || w.Header().Get("Location") != want {
			t.Errorf("%s: %d %v", target, w.Code, w.Header())
		}
		if got := w.Header().Get("Cache-Control"); got != cache {
			t.Errorf("%s: Cache-Control %q, want %q", target, got, cache)
		}
	}
}
