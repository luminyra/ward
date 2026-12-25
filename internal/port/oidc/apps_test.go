package oidc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

const digest, earlier = "0123456789abcdef0123456789abcdef", "fedcba9876543210fedcba9876543210"

// icons holds the images of one icon, by digest and size.
type icons struct {
	digest string
	err    error
}

func (i icons) Stored(ctx context.Context, id uuid.UUID, digest string, size int) ([]byte, error) {
	return i.Image(ctx, id, digest, size)
}

func (i icons) Image(_ context.Context, _ uuid.UUID, digest string, size int) ([]byte, error) {
	switch {
	case i.err != nil:
		return nil, i.err
	case digest != i.digest || !app.IconSize(size):
		return nil, app.ErrNoIcon
	}
	return []byte("image " + digest), nil
}

func get(p *Provider, target string) *httptest.ResponseRecorder {
	return do(p, httptest.NewRequest(http.MethodGet, target, nil))
}

func TestProfiles(t *testing.T) {
	p, f := setup(t)
	id := f.a.ID().String()
	ask := func(ids ...string) []profile {
		t.Helper()
		w := get(p, p.issuer+appsPath+"?"+url.Values{"app_id": ids}.Encode())
		if w.Code != http.StatusOK || w.Header().Get("Access-Control-Allow-Origin") != "*" || w.Header().Get("Cache-Control") != "public, max-age=60" {
			t.Fatalf("%d %v", w.Code, w.Header())
		}
		var got struct{ Apps []profile }
		if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil || got.Apps == nil {
			t.Fatalf("%s: %v", w.Body, err)
		}
		return got.Apps
	}
	if got := ask(id); len(got) != 1 || got[0] != (profile{AppID: id, Name: "shop"}) {
		t.Fatalf("without an icon: %+v", got)
	}
	f.a.SetIcon(digest)
	want := profile{AppID: id, Name: "shop", IconURL: "https://auth.test/oauth2/apps/" + id + "/icon/" + digest + "/128.png"}
	if got := ask(uuid.NewV7().String(), "none", id, strings.ToUpper(id)); len(got) != 1 || got[0] != want {
		t.Fatalf("got %+v", got)
	}
	if got := ask("none"); len(got) != 0 {
		t.Fatalf("an unknown app: %+v", got)
	}
	for name, ids := range map[string][]string{"no app": nil, "too many": make([]string, maxApps+1)} {
		if w := get(p, p.issuer+appsPath+"?"+url.Values{"app_id": ids}.Encode()); w.Code != http.StatusBadRequest {
			t.Errorf("%s: %d", name, w.Code)
		}
	}
	f.deny = true
	if w := get(p, p.issuer+appsPath+"?app_id="+id); w.Code != http.StatusTooManyRequests {
		t.Fatalf("over the limit: %d", w.Code)
	}
}

func TestIcon(t *testing.T) {
	p, f := setup(t)
	p.Icons = icons{digest: digest}
	f.a.SetIcon(digest)
	at := func(app, digest, file string) string {
		return p.issuer + appsPath + "/" + app + "/icon/" + digest + "/" + file
	}
	id := f.a.ID().String()

	// One of an app in the cache takes nothing of the limit.
	f.deny, f.cached = true, true
	w := get(p, IconURL(p.issuer+"/", f.a))
	want := map[string]string{
		"Content-Type": "image/png", "Cache-Control": "public, max-age=31536000, immutable", "X-Content-Type-Options": "nosniff",
		"Content-Security-Policy": "default-src 'none'; frame-ancestors 'none'; sandbox", "Cross-Origin-Resource-Policy": "cross-origin", "Content-Length": "38",
	}
	if w.Code != http.StatusOK || w.Body.String() != "image "+digest {
		t.Fatalf("%d %s", w.Code, w.Body)
	}
	for name, value := range want {
		if got := w.Header().Get(name); got != value {
			t.Errorf("%s is %q, want %q", name, got, value)
		}
	}
	// Any other does, before the app is looked for.
	f.queries = 0
	for name, target := range map[string]string{"another icon": at(id, earlier, "128.png"), "another app": at(uuid.NewV7().String(), digest, "128.png"), "no ID": at("none", digest, "128.png")} {
		if w := get(p, target); w.Code != http.StatusTooManyRequests || f.queries != 0 {
			t.Errorf("%s, over the limit: %d after %d queries", name, w.Code, f.queries)
		}
	}
	f.cached = false
	if w := get(p, at(id, digest, "128.png")); w.Code != http.StatusTooManyRequests || f.queries != 0 {
		t.Fatalf("not in the cache, over the limit: %d after %d queries", w.Code, f.queries)
	}
	f.deny = false

	// The one before leads to the one in its place.
	w = get(p, at(id, earlier, "64.png"))
	if w.Code != http.StatusTemporaryRedirect || w.Header().Get("Location") != at(id, digest, "64.png") || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v", w.Code, w.Header())
	}
	missing := func(name, target string) {
		t.Helper()
		if w := get(p, target); w.Code != http.StatusNotFound || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("%s: %d %v", name, w.Code, w.Header())
		}
	}
	for _, file := range []string{"32.png", "128.svg", "128", "0128.png", "+128.png", "x.png"} {
		missing(file, at(id, digest, file))
	}
	missing("another app", at(uuid.NewV7().String(), digest, "128.png"))
	missing("no ID", at("none", digest, "128.png"))
	// Set at another instance, before this one hears of it, and gone since.
	f.a.SetIcon(earlier)
	if w := get(p, at(id, digest, "128.png")); w.Code != http.StatusOK {
		t.Fatalf("a newer icon: %d", w.Code)
	}
	missing("gone from the database", at(id, earlier, "128.png"))
	f.a.SetIcon("")
	missing("removed", at(id, earlier, "128.png"))

	f.a.SetIcon(digest)
	p.Icons = icons{err: errors.New("database down")}
	if w := get(p, at(id, digest, "128.png")); w.Code != http.StatusInternalServerError {
		t.Fatalf("%d", w.Code)
	}
}

func TestPageShowsTheApp(t *testing.T) {
	p, f := setup(t)
	f.signedOut = true
	q := url.Values{"client_id": {f.a.ID().String()}, "redirect_uri": {redirect}, "response_type": {"code"}, "code_challenge_method": {"S256"}, "code_challenge": {"E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"}}
	login := p.issuer + loginPath + "?" + q.Encode()
	page := get(p, login).Body.String()
	if !strings.Contains(page, `aria-hidden="true">S</span>`) || strings.Contains(page, ".png") {
		t.Fatalf("without an icon:\n%s", page)
	}
	f.a.SetIcon(digest)
	page = get(p, login).Body.String()
	icon := IconURL(p.issuer, f.a)
	if field(t, page, "<img src") != icon || field(t, page, "srcset") != strings.Replace(icon, "128.png", "64.png", 1)+" 64w, "+icon+" 128w, "+strings.Replace(icon, "128.png", "256.png", 1)+" 256w" {
		t.Fatalf("the icon:\n%s", page)
	}
	if !strings.Contains(page, "Sign in to shop") {
		t.Fatal("the name is not there")
	}
	// It is there in another language too, and nothing that the browser posts
	// says where it is.
	posted := pick(t, p, page, url.Values{"language": {"zh-CN"}}).Body.String()
	if field(t, posted, "<img src") != icon || strings.Contains(field(t, page, pageField), "/icon/") {
		t.Fatalf("after a pick:\n%s", posted)
	}
	// A page whose heading is not the app's name says it beside the icon.
	forgot := get(p, p.issuer+forgotPath+"?"+q.Encode()).Body.String()
	if !strings.Contains(forgot, "</span>shop</div>") {
		t.Fatalf("another page:\n%s", forgot)
	}
	// One about no app has neither.
	if about := get(p, p.issuer+loginPath).Body.String(); strings.Contains(about, `<div class="app">`) {
		t.Fatalf("a page about no app:\n%s", about)
	}
}

// The letters and the tint are those of the consoles, whose test has the same
// examples.
func TestLettersAndTint(t *testing.T) {
	for name, want := range map[string]string{
		"shop": "S", "Night Shop": "NS", "ward.admin": "WA", " my_app-two ": "MA", "山隅书店": "山", "山隅 书店": "山书", "": "?", "--": "?",
	} {
		if got := initials(name); got != want {
			t.Errorf("%q: %q, want %q", name, got, want)
		}
	}
	for id, want := range map[string]int{"": 8, "77617264-0000-8000-8000-636f6e736f6c": 1, "01a2a202-8d43-7a49-bd6d-8588e016ad4f": 3} {
		if got := tintOf(id); got != want {
			t.Errorf("%q: %d, want %d", id, got, want)
		}
	}
}
