//go:build integration

package e2e

import (
	"net/http"
	"testing"

	"github.com/luminyra/ward/internal/adapter/wechat/wechattest"
	"github.com/luminyra/ward/internal/port/rpc"
)

// A user's picture is set by themselves, a backend and the operator, told to
// the apps as it is, and to OpenID Connect clients as a URL alone.
func TestPictures(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	shop := newClient(t, h, "Shop", "")
	blog := newClient(t, h, "Blog", shop.id)
	hooks, got := receiver(t)
	secret := createWebhook(t, c, shop.id, hooks, "")
	users := "/v1/apps/" + shop.id + "/users"

	created := c.do("POST", users, admin(),
		`{"username":"ada","email":"ada@example.test","displayName":"Ada","picture":"ada/1.png","passwordHash":"`+bcryptOf(t)+`"}`)
	userID, _ := created.body["userId"].(string)
	if created.status != http.StatusOK || created.body["picture"] != "ada/1.png" {
		t.Fatalf("create: %d %v", created.status, created.body)
	}
	if n := next(t, got, secret); n.Type != "user.created" || n.Data.User.Picture != "ada/1.png" {
		t.Fatalf("created: %+v", n)
	}
	if r := c.do("POST", users, admin(), `{"username":"bob","picture":"http://example.test/bob.png","passwordHash":"`+bcryptOf(t)+`"}`); r.status != http.StatusBadRequest {
		t.Fatalf("plain http: %d %v", r.status, r.body)
	}

	b := newBrowser(h)
	login := b.send(shop.authorize(), nil).location(t).String()
	b.send(login, passwordForm("ada", password)).location(t)
	// claims are the ID token's, userinfo's and the access token's of a new
	// session of the app.
	claims := func(a oidcClient, scope string) (id, info, access map[string]any) {
		t.Helper()
		tokens := b.send("/oauth2/token", a.exchange(codeOf(t, b.send(a.authorize("scope", scope), nil), a)), "Origin", appOrigin).json(t)
		raw, _ := tokens["access_token"].(string)
		idToken, _ := tokens["id_token"].(string)
		return claimsOf(t, idToken), b.send("/oauth2/userinfo", nil, "Authorization", "Bearer "+raw).json(t), claimsOf(t, raw)
	}
	// want checks the claim of the app's users, nil for none.
	want := func(a oidcClient, picture any) {
		t.Helper()
		id, info, access := claims(a, "openid profile")
		if id["picture"] != picture || info["picture"] != picture || access["picture"] != nil || id["name"] == nil {
			t.Fatalf("picture %v: ID token %v, userinfo %v, access token %v", picture, id, info, access)
		}
	}
	want(shop, nil)
	set := func(pictureURL string) response {
		return c.do("POST", "/v1/apps/"+shop.id+":setPictureURL", admin(), asJSON(t, map[string]string{"pictureUrl": pictureURL}))
	}
	if r := set("https://cdn.example.com/"); r.status != http.StatusBadRequest {
		t.Fatalf("a URL without {key}: %d %v", r.status, r.body)
	}
	if r := set("https://cdn.example.com/{key}"); r.status != http.StatusOK || r.body["pictureUrl"] != "https://cdn.example.com/{key}" {
		t.Fatalf("set the picture URL: %d %v", r.status, r.body)
	}
	want(shop, "https://cdn.example.com/ada/1.png")
	if id, _, _ := claims(shop, "openid email"); id["picture"] != nil || id["name"] != nil {
		t.Fatalf("without the profile scope: %v", id)
	}
	// The app that shares the user has not said where the pictures are.
	want(blog, nil)

	// The user, whose name stays where a picture comes alone.
	in := c.do("POST", "/v1/sessions:login", map[string]string{rpc.AppHeader: blog.id}, `{"identifier":"ada","password":"`+password+`"}`)
	access, _ := in.body["accessToken"].(string)
	me := map[string]string{rpc.AppHeader: blog.id, "Authorization": "Bearer " + access}
	const photo = "https://photos.example.org/ada.jpg?s=96"
	if r := c.do("POST", "/v1/me:update", me, `{"picture":"`+photo+`"}`); r.status != http.StatusOK || r.body["picture"] != photo || r.body["displayName"] != "Ada" {
		t.Fatalf("by the user: %d %v", r.status, r.body)
	}
	if n := next(t, got, secret); n.Type != "user.updated" || n.Data.User.Picture != photo || n.Data.User.DisplayName != "Ada" {
		t.Fatalf("updated: %+v", n)
	}
	want(shop, photo)
	want(blog, photo)
	if r := c.do("POST", "/v1/me:update", me, `{"displayName":"Countess"}`); r.body["picture"] != photo || r.body["displayName"] != "Countess" {
		t.Fatalf("a name alone: %d %v", r.status, r.body)
	}
	next(t, got, secret)

	// A backend, with a secret key.
	key, _ := c.do("POST", "/v1/apps/"+shop.id+"/secretKeys", admin(), `{}`).body["secret"].(string)
	backend := map[string]string{"Authorization": "Bearer " + key}
	if r := c.do("POST", "/v1/users/"+userID+":update", backend, `{"picture":""}`); r.status != http.StatusOK || r.body["picture"] != "" || r.body["displayName"] != "Countess" {
		t.Fatalf("by the backend: %d %v", r.status, r.body)
	}
	if n := next(t, got, secret); n.Type != "user.updated" || n.Data.User.Picture != "" {
		t.Fatalf("cleared: %+v", n)
	}
	want(shop, nil)
	other := newClient(t, h, "Other", "")
	strange, _ := c.do("POST", "/v1/apps/"+other.id+"/secretKeys", admin(), `{}`).body["secret"].(string)
	if r := c.do("POST", "/v1/users/"+userID+":update", map[string]string{"Authorization": "Bearer " + strange}, `{"picture":"x"}`); r.status != http.StatusNotFound {
		t.Fatalf("another pool's backend: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/users/"+userID+":update", me, `{"picture":"x"}`); r.status == http.StatusOK {
		t.Fatalf("a user as a backend: %d %v", r.status, r.body)
	}

	// The operator, and the last word of the user is told as they go.
	if r := c.do("POST", users+"/"+userID+":update", admin(), `{"displayName":"","picture":"ada/2.png"}`); r.status != http.StatusOK ||
		r.body["picture"] != "ada/2.png" || r.body["displayName"] != "" {
		t.Fatalf("by the operator: %d %v", r.status, r.body)
	}
	next(t, got, secret)
	if r := c.do("POST", users+"/"+userID+":delete", admin(), `{}`); r.status != http.StatusOK {
		t.Fatalf("delete: %d %v", r.status, r.body)
	}
	if n := next(t, got, secret); n.Type != "user.deleted" || n.Data.User.UserID != userID || n.Data.User.Email+n.Data.User.Username+n.Data.User.DisplayName+n.Data.User.Phone+n.Data.User.Picture != "" {
		t.Fatalf("deleted: %+v", n)
	}
}

// A new account takes the picture its provider tells where the app says so.
func TestPictureOfAProvider(t *testing.T) {
	t.Parallel()
	h, fake := startWeChat(t)
	u := newUpstream(t, nil)
	const photo = "https://photos.example.org/ada=s96-c"
	for _, take := range []bool{false, true} {
		want := map[bool]any{true: photo}[take]
		shop := newClient(t, h, "Shop", "")
		setProvider(t, h, shop, asJSON(t, map[string]any{
			"provider":     map[string]any{"id": "google", "name": "Google", "issuer": u.URL, "clientId": upstreamClient, "takePicture": take},
			"clientSecret": upstreamSecret,
		}))
		setProvider(t, h, shop, asJSON(t, map[string]any{
			"provider": map[string]any{"id": "wechat", "name": "WeChat", "kind": "wechat", "takePicture": take,
				"wechat": map[string]any{"openAppId": openApp, "signUp": true}},
			"wechatOpenSecret": "open-secret",
		}))
		b := newBrowser(h)
		login := b.send(shop.authorize(), nil).location(t).String()
		ada := person{sub: "g-ada", email: "ada@example.test", name: "Ada", picture: photo, verified: true}
		back := b.send(callback(u.consent(t, b.away(t, login, "google"), ada)), nil).location(t).String()
		if got := idClaims(t, h, shop, codeOf(t, b.send(back, nil), shop)); got["name"] != "Ada" || got["picture"] != want {
			t.Fatalf("take %t, an OpenID Provider's: %v", take, got)
		}

		// WeChat's waits with the identity until its user asks for an account.
		b = newBrowser(h)
		held := b.send(scan(t, fake, b.away(t, login, "wechat"), wechattest.Person{User: "bo", Nickname: "Bo", Picture: photo}), nil).location(t).String()
		page := b.send(held, nil)
		page.shows(t, http.StatusOK, "Create a new account with WeChat")
		form := map[string][]string{"action": {"sign_up_held"}, "provider": {"wechat"}}
		if mark := marked.FindStringSubmatch(page.text); mark != nil {
			form["held"] = []string{mark[1]}
		}
		back = b.send(held, form).location(t).String()
		if got := idClaims(t, h, shop, codeOf(t, b.send(back, nil), shop)); got["name"] != "Bo" || got["picture"] != want {
			t.Fatalf("take %t, WeChat's: %v", take, got)
		}
	}
}
