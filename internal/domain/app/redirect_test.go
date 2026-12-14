package app

import (
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"
)

func TestRedirects(t *testing.T) {
	a, err := New(uuid.New(), "Shop", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{
		"", "/callback", "http://example.com/callback", "https://", "https://example.com/callback#done", "https://example.com/#",
		"https://user@example.com/", "https://example.com/a b", "https://example.com/é", "javascript:alert(1)", "data:text/html,x",
		"myapp:/callback", "https://example.com/" + strings.Repeat("a", 2000),
	} {
		if err := a.SetRedirects(Redirects{URIs: []string{bad}}); err == nil {
			t.Errorf("%q was accepted", bad)
		}
		if err := a.SetRedirects(Redirects{PostLogoutURIs: []string{bad}}); err == nil {
			t.Errorf("%q was accepted after sign-out", bad)
		}
	}
	if err := a.SetRedirects(Redirects{URIs: slices.Repeat([]string{"https://example.com/"}, MaxRedirectURIs+1)}); err == nil {
		t.Error("too many were accepted")
	}
	if err := a.SetRedirects(Redirects{
		URIs: []string{
			"https://example.com/callback?x=1", "http://127.0.0.1/cb", "http://[::1]:8080/cb", "http://localhost:3000/cb",
			"com.example.app:/callback", "https://example.com/callback?x=1",
		},
		PostLogoutURIs: []string{"https://example.com/bye"},
	}); err != nil {
		t.Fatal(err)
	}
	if got := a.Redirects(); len(got.URIs) != 5 || len(got.PostLogoutURIs) != 1 {
		t.Fatalf("got %+v", got)
	}
	for uri, want := range map[string]bool{
		"https://example.com/callback?x=1": true, "https://example.com/callback": false, "https://example.com:443/callback?x=1": false,
		"com.example.app:/callback": true, "http://127.0.0.1:51004/cb": true, "http://[::1]/cb": true, "http://localhost/cb": true,
		"http://127.0.0.1:51004/other": false, "http://127.0.0.2/cb": false, "https://127.0.0.1/cb": false,
		"http://127.0.0.1.evil.test/cb": false, "http://127.0.0.1:1@evil.test/cb": false, "": false,
	} {
		if got := a.AllowsRedirect(uri); got != want {
			t.Errorf("AllowsRedirect(%q) = %v", uri, got)
		}
	}
	if !a.AllowsPostLogout("https://example.com/bye") || a.AllowsPostLogout("https://example.com/bye?next=1") {
		t.Error("AllowsPostLogout")
	}
	if err := a.SetRedirects(Redirects{}); err != nil || a.AllowsRedirect("com.example.app:/callback") {
		t.Errorf("turned off: %v", err)
	}
}
