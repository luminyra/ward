package user

import (
	"strings"
	"testing"
)

func TestParsePicture(t *testing.T) {
	for s, isURL := range map[string]bool{
		"": false,
		"https://lh3.googleusercontent.com/a/ACg8ocK=s96-c":             true,
		"https://cdn.example.com:8443/u/1.png?w=96&h=96#face":           true,
		"https://cdn.example.com/%E5%A4%B4.png":                         true,
		"https://" + strings.Repeat("a", maxPictureURL-len("https://")): true,
		"ada.png":                              false,
		"0193a4c2/avatars/K3M9-PQ7W_2x~1.webp": false,
		"https/ada.png":                        false,
		"..ada/...":                            false,
		strings.Repeat("a", maxPictureKey):     false,
	} {
		p, err := ParsePicture(s)
		if err != nil || string(p) != s || p.IsURL() != isURL {
			t.Errorf("%q: %q, a URL %t, %v", s, p, p.IsURL(), err)
		}
	}
	for _, s := range []string{
		"http://cdn.example.com/a.png", "HTTPS://cdn.example.com/a.png", "//cdn.example.com/a.png", "javascript:alert(1)", "data:image/png,x",
		"https://", "https:///a.png", "https://:443/a.png", "https://ada@example.com/a.png", "https://ada:pw@example.com/a.png", "https://@example.com/",
		"https://cdn.example.com/a b", "https://cdn.example.com/\n", "https://cdn.example.com/\"onload=", "https://cdn.example.com/<b>",
		`https://cdn.example.com\@evil.test/`, "https://cdn.example.com/头.png", "https://cdn.example.com/%zz", "https://cdn.example.com:port/",
		"https://" + strings.Repeat("a", maxPictureURL-len("https://")+1),
		" ", "a b", "a\x00", "a\n", "头.png", "a?b", "a#b", "a%2fb", "a:b", `a\b`, "/a", "a/", "a//b", ".", "..", "a/../b", "./a",
		strings.Repeat("a", maxPictureKey+1),
	} {
		if _, err := ParsePicture(s); err == nil {
			t.Errorf("%q was accepted", s)
		}
	}
}
