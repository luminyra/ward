//go:build integration

package e2e

import (
	"bytes"
	"encoding/base64"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/luminyra/ward/internal/port/rpc"
)

// square is a PNG image of one color, w pixels wide and h high.
func square(t *testing.T, w, h int, c color.Color) string {
	t.Helper()
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.Set(x, y, c)
		}
	}
	var out bytes.Buffer
	if err := png.Encode(&out, m); err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(out.Bytes())
}

// An operator gives an app its icon, which anyone may then read, by the app's
// ID, on ward's login page and from the URL that the API gives.
func TestAppIcons(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	shop, blog := newClient(t, h, "Shop", ""), newClient(t, h, "Blog", "")
	path := "/v1/apps/" + shop.id
	set := func(header map[string]string, image string) response {
		return c.do("POST", path+":setIcon", header, asJSON(t, map[string]string{"image": image}))
	}
	red, blue := square(t, 300, 200, color.NRGBA{R: 255, A: 255}), square(t, 128, 128, color.NRGBA{B: 255, A: 255})

	// The operator's alone, as the name is.
	secretKey, _ := c.do("POST", path+"/secretKeys", admin(), "{}").body["secret"].(string)
	for name, header := range map[string]map[string]string{"anyone": nil, "a backend": {"Authorization": "Bearer " + secretKey}, "a browser": {rpc.AppHeader: shop.id}} {
		renamed := c.do("POST", path+":rename", header, `{"name":"Mine"}`)
		if r := set(header, red); r.status < 400 || r.status != renamed.status {
			t.Fatalf("%s: %d, and %d for the name", name, r.status, renamed.status)
		}
	}
	if r := set(admin(), base64.StdEncoding.EncodeToString([]byte("<svg/>"))); r.status != http.StatusBadRequest || !strings.Contains(asJSON(t, r.body), "ICON_FORMAT") {
		t.Fatalf("an SVG: %d %v", r.status, r.body)
	}
	if r := set(admin(), red); r.status != http.StatusOK {
		t.Fatalf("set: %d %v", r.status, r.body)
	}

	// iconOf is the icon that the API and the public profile agree on.
	iconOf := func() string {
		t.Helper()
		got, _ := c.do("GET", path, admin(), "").body["iconUrl"].(string)
		profile := c.do("GET", "/oauth2/apps?app_id="+shop.id+"&app_id="+blog.id, map[string]string{"Origin": "https://anywhere.example.test"}, "")
		all, _ := profile.body["apps"].([]any)
		if len(all) != 2 || profile.header.Get("Access-Control-Allow-Origin") != "*" {
			t.Fatalf("profiles: %d %v", profile.status, profile.body)
		}
		first, second := all[0].(map[string]any), all[1].(map[string]any)
		if len(first) != 3 || first["app_id"] != shop.id || first["name"] != "Shop" || first["icon_url"] != got || second["icon_url"] != "" {
			t.Fatalf("profiles: %v, and %q in the API", all, got)
		}
		return got
	}
	fetch := func(url string) (*http.Response, []byte) {
		t.Helper()
		req, err := http.NewRequestWithContext(t.Context(), http.MethodGet, c.base+strings.TrimPrefix(url, issuer), nil)
		if err != nil {
			t.Fatal(err)
		}
		resp, err := http.DefaultTransport.RoundTrip(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		body, err := io.ReadAll(resp.Body)
		if err != nil {
			t.Fatal(err)
		}
		return resp, body
	}
	first := iconOf()
	for _, size := range []string{"64", "128", "256"} {
		resp, body := fetch(strings.TrimSuffix(first, "128.png") + size + ".png")
		if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "image/png" || !strings.Contains(resp.Header.Get("Cache-Control"), "immutable") {
			t.Fatalf("%s: %d %v", size, resp.StatusCode, resp.Header)
		}
		if m, err := png.DecodeConfig(bytes.NewReader(body)); err != nil || m.Width != m.Height {
			t.Fatalf("%s: %v, %v", size, m, err)
		}
	}
	b := newBrowser(h)
	if page := b.send(b.send(shop.authorize(), nil).location(t).String(), nil); !strings.Contains(page.text, first) {
		t.Fatalf("the login page:\n%s", page.text)
	}

	// Another icon has another URL, to which the one before leads.
	if r := set(admin(), blue); r.status != http.StatusOK {
		t.Fatalf("replace: %d %v", r.status, r.body)
	}
	second := iconOf()
	if resp, _ := fetch(first); second == first || resp.StatusCode != http.StatusTemporaryRedirect || resp.Header.Get("Location") != second {
		t.Fatalf("%s before and %s after: %d %v", first, second, resp.StatusCode, resp.Header)
	}
	// What else is changed leaves the icon.
	if r := c.do("POST", path+":setSignIn", admin(), `{"methods":["password","code"]}`); r.body["iconUrl"] != second {
		t.Fatalf("after another change: %v", r.body)
	}
	if r := c.do("POST", path+":removeIcon", admin(), "{}"); r.status != http.StatusOK || r.body["iconUrl"] != "" {
		t.Fatalf("remove: %d %v", r.status, r.body)
	}
	if resp, _ := fetch(second); iconOf() != "" || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("removed: %d", resp.StatusCode)
	}

	events := c.do("GET", path+"/events?pageSize=2", admin(), "")
	list, _ := events.body["events"].([]any)
	token, _ := events.body["nextPageToken"].(string)
	if len(list) != 2 || token == "" {
		t.Fatalf("events: %d %v", events.status, events.body)
	}
	newest := list[0].(map[string]any)
	if newest["type"] != "icon_removed" || newest["userId"] != "" || newest["ipAddress"] == "" || newest["userAgent"] != "e2e browser" {
		t.Fatalf("recorded %v", newest)
	}
	rest, _ := c.do("GET", path+"/events?pageToken="+token, admin(), "").body["events"].([]any)
	// Before it, the app got the secret key that the test calls with.
	if len(rest) != 2 || rest[0].(map[string]any)["type"] != "icon_set" || rest[1].(map[string]any)["type"] != "secret_key_created" {
		t.Fatalf("the second page: %v", rest)
	}

	// An icon goes with its app.
	_ = set(admin(), red)
	if r := c.do("POST", path+":delete", admin(), `{"confirmName":"Shop"}`); r.status != http.StatusOK {
		t.Fatalf("delete: %d %v", r.status, r.body)
	}
	if resp, _ := fetch(first); resp.StatusCode != http.StatusNotFound {
		t.Fatalf("the icon of a deleted app: %d", resp.StatusCode)
	}
}
