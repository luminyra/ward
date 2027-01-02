//go:build integration

package e2e

import (
	"net/http"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/ward/internal/port/rpc"
	"golang.org/x/crypto/bcrypt"
)

// Two apps of one pool: an account signed up by username in one signs in to
// the other, which hears of its changes too, and an operator moves in users
// known by phone.
func TestAccountsByUsernameAndPhone(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	newApp := func(body string, wantClosed bool) string {
		t.Helper()
		r := c.do("POST", "/v1/apps", admin(), body)
		id, _ := r.body["appId"].(string)
		if r.status != http.StatusOK || !isUUID(id) {
			t.Fatalf("create app: %d %v", r.status, r.body)
		}
		if kinds, ok := r.body["signUp"].([]any); !ok || (len(kinds) == 0) != wantClosed {
			t.Fatalf("create app with sign-up closed=%t: %v", wantClosed, r.body)
		}
		return id
	}
	shop := newApp(`{"name":"Shop"}`, false)
	blog := newApp(`{"name":"Blog","shareUsersWith":"`+shop+`"}`, false)
	alone := newApp(`{"name":"Alone","closeSignUp":true}`, true)
	closed := c.do("GET", "/v1/apps/"+alone, admin(), "")
	if kinds, ok := closed.body["signUp"].([]any); !ok || len(kinds) != 0 {
		t.Fatalf("expected sign-up to be closed at creation: %v", closed.body)
	}
	if r := c.do("POST", "/v1/users:register", map[string]string{rpc.AppHeader: alone}, `{"email":"new@example.test","password":"`+password+`"}`); r.status != http.StatusBadRequest {
		t.Fatalf("registration in a closed app: %d %v", r.status, r.body)
	}
	if a := c.do("GET", "/v1/apps/"+blog, admin(), ""); a.body["poolId"] != shop {
		t.Fatalf("get app: %v", a.body)
	}
	if r := c.do("POST", "/v1/apps", admin(), `{"name":"Lost","shareUsersWith":"`+uuid.NewV7().String()+`"}`); r.status != http.StatusBadRequest {
		t.Fatalf("sharing with no app: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/apps/"+shop+":setSignUp", admin(), `{"identifiers":["nickname"]}`); r.status != http.StatusBadRequest {
		t.Fatalf("sign up by nickname: %d %v", r.status, r.body)
	}
	set := c.do("POST", "/v1/apps/"+shop+":setSignUp", admin(), `{"identifiers":["username","email"]}`)
	if set.status != http.StatusOK {
		t.Fatalf("set sign up: %d %v", set.status, set.body)
	}

	url, got := receiver(t)
	secret := createWebhook(t, c, blog, url, "")

	inShop, inBlog := map[string]string{rpc.AppHeader: shop}, map[string]string{rpc.AppHeader: blog}
	signUp := `{"username":"countess","password":"` + password + `"}`
	if r := c.do("POST", "/v1/users:register", inBlog, signUp); r.status != http.StatusBadRequest {
		t.Fatalf("the blog signs up by address alone: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/users:register", inShop, signUp); r.status != http.StatusOK {
		t.Fatalf("register: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/users:register", inShop, signUp); r.status != http.StatusConflict || reason(r) != "USERNAME_TAKEN" {
		t.Fatalf("a taken username: %d %v", r.status, r.body)
	}
	n := next(t, got, secret)
	if n.Type != "user.created" || n.Data.AppID != blog || n.Data.User.Username != "countess" || n.Data.User.Email != "" {
		t.Fatalf("the blog heard %+v", n)
	}

	login := func(headers map[string]string, identifier string) response {
		return c.do("POST", "/v1/sessions:login", headers, `{"identifier":"`+identifier+`","password":"`+password+`"}`)
	}
	signedIn := login(inBlog, "Countess")
	access, _ := signedIn.body["accessToken"].(string)
	if signedIn.status != http.StatusOK || access == "" {
		t.Fatalf("sign in: %d %v", signedIn.status, signedIn.body)
	}
	if claims := claimsOf(t, access); claims["preferred_username"] != "countess" || claims["email"] != nil {
		t.Fatalf("claims %v", claims)
	}
	if r := login(map[string]string{rpc.AppHeader: alone}, "countess"); reason(r) != "INVALID_LOGIN" {
		t.Fatalf("an app with users of its own: %d %v", r.status, r.body)
	}

	// Sessions of every app of the pool are the user's to see.
	if r := login(inShop, "countess"); r.status != http.StatusOK {
		t.Fatalf("sign in to the shop: %d %v", r.status, r.body)
	}
	me := map[string]string{rpc.AppHeader: blog, "Authorization": "Bearer " + access}
	listed, _ := c.do("GET", "/v1/me/sessions", me, "").body["sessions"].([]any)
	var apps []string
	for _, s := range listed {
		id, _ := s.(map[string]any)["appId"].(string)
		apps = append(apps, id)
	}
	if got := strings.Join(apps, " "); !strings.Contains(got, shop) || !strings.Contains(got, blog) {
		t.Fatalf("sessions of %q", got)
	}
	renamed := c.do("POST", "/v1/me:setUsername", me, `{"username":"lovelace","password":"`+password+`"}`)
	if renamed.status != http.StatusOK || renamed.body["username"] != "lovelace" {
		t.Fatalf("set username: %d %v", renamed.status, renamed.body)
	}
	if n := next(t, got, secret); n.Type != "user.updated" || n.Data.User.Username != "lovelace" {
		t.Fatalf("the blog heard %+v", n)
	}
	if r := login(inShop, "countess"); reason(r) != "INVALID_LOGIN" {
		t.Fatalf("the old name: %d %v", r.status, r.body)
	}

	// A number moved in by the operator signs in with the password it had.
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.MinCost)
	if err != nil {
		t.Fatal(err)
	}
	moved := c.do("POST", "/v1/apps/"+alone+"/users", admin(), `{"phone":"+8613800138000","phoneVerified":true,"passwordHash":"`+string(hash)+`"}`)
	if moved.status != http.StatusOK || moved.body["phone"] != "+8613800138000" || moved.body["phoneVerified"] != true {
		t.Fatalf("create by phone: %d %v", moved.status, moved.body)
	}
	found := c.do("GET", "/v1/apps/"+alone+"/users?identifier=%2B8613800138000", admin(), "")
	if users, _ := found.body["users"].([]any); len(users) != 1 {
		t.Fatalf("list by phone: %d %v", found.status, found.body)
	}
	if r := login(map[string]string{rpc.AppHeader: alone}, "+8613800138000"); r.status != http.StatusOK {
		t.Fatalf("sign in by phone: %d %v", r.status, r.body)
	}
	if again := c.do("POST", "/v1/apps/"+alone+"/users", admin(), `{"phone":"+8613800138000","passwordHash":"`+string(hash)+`"}`); reason(again) != "PHONE_TAKEN" {
		t.Fatalf("a taken number: %d %v", again.status, again.body)
	}
}
