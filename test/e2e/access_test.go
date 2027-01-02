//go:build integration

package e2e

import (
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/luminyra/ward/internal/port/rpc"
)

// An app's backend says who has which role, in the app and in organizations of
// its pool; access tokens carry them, and a refresh switches organization.
func TestOrganizationsAndRoles(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	shop := newClient(t, h, "Shop", "")
	blog := newClient(t, h, "Blog", shop.id)
	other := newClient(t, h, "Other", "")
	backendOf := func(a oidcClient) map[string]string {
		key := c.do("POST", "/v1/apps/"+a.id+"/secretKeys", admin(), `{}`)
		secret, _ := key.body["secret"].(string)
		return map[string]string{"Authorization": "Bearer " + secret}
	}
	shopKey, blogKey, otherKey := backendOf(shop), backendOf(blog), backendOf(other)
	userID := func(a oidcClient, name string) string {
		made := c.do("POST", "/v1/apps/"+a.id+"/users", admin(), `{"username":"`+name+`","passwordHash":"`+bcryptOf(t)+`"}`)
		id, _ := made.body["userId"].(string)
		return id
	}
	ada, grace, stranger := userID(shop, "ada"), userID(shop, "grace"), userID(other, "eve")

	want := func(r response, status int, why string) response {
		t.Helper()
		if r.status != status || why != "" && reason(r) != why {
			t.Fatalf("want %d %s: %d %v", status, why, r.status, r.body)
		}
		return r
	}
	ok := func(method, path string, headers map[string]string, body string) response {
		t.Helper()
		return want(c.do(method, path, headers, body), http.StatusOK, "")
	}
	create := func(name string) string {
		id, _ := ok("POST", "/v1/organizations", shopKey, `{"name":"`+name+`"}`).body["organizationId"].(string)
		return id
	}
	acme, globex := create(" Acme "), create("Globex")
	want(c.do("POST", "/v1/organizations", shopKey, `{"name":"  "}`), http.StatusBadRequest, "")
	// Only an app's backend decides.
	want(c.do("POST", "/v1/organizations", map[string]string{rpc.AppHeader: shop.id}, `{"name":"Mine"}`), http.StatusUnauthorized, "")

	member := ok("POST", "/v1/organizations/"+acme+"/members/"+ada+":set", shopKey, `{"roles":["owner","billing:read","owner"]}`)
	if got := stringsOf(member.body["roles"]); !slices.Equal(got, []string{"billing:read", "owner"}) {
		t.Fatalf("roles: %v", member.body)
	}
	want(c.do("POST", "/v1/organizations/"+acme+"/members/"+ada+":set", shopKey, `{"roles":["Not A Role"]}`), http.StatusBadRequest, "")
	want(c.do("POST", "/v1/organizations/"+acme+"/members/"+stranger+":set", shopKey, `{}`), http.StatusNotFound, "USER_NOT_FOUND")
	want(c.do("POST", "/v1/users/"+stranger+":setRoles", shopKey, `{"roles":["editor"]}`), http.StatusNotFound, "USER_NOT_FOUND")
	ok("POST", "/v1/organizations/"+acme+"/members/"+grace+":set", shopKey, `{}`)
	ok("POST", "/v1/users/"+ada+":setRoles", shopKey, `{"roles":["editor"]}`)

	// Whom to tell of what waits for an editor: those who hold the role in the
	// app itself and may sign in, a page at a time.
	ok("POST", "/v1/users/"+grace+":setRoles", shopKey, `{"roles":["editor:draft","viewer"]}`)
	holders := func(headers map[string]string, query string) []string {
		t.Helper()
		var ids []string
		for next := ""; ; {
			r := ok("GET", "/v1/access/users?page_size=1&page_token="+url.QueryEscape(next)+query, headers, "")
			users, _ := r.body["users"].([]any)
			for _, u := range users {
				id, _ := u.(map[string]any)["userId"].(string)
				ids = append(ids, id)
			}
			if next, _ = r.body["nextPageToken"].(string); next == "" {
				slices.Sort(ids)
				return ids
			}
		}
	}
	both := slices.Sorted(slices.Values([]string{ada, grace}))
	for _, tc := range []struct {
		headers map[string]string
		query   string
		want    []string
	}{
		{shopKey, "&roles=editor", []string{ada}},
		{shopKey, "&roles=editor&roles=viewer", both},
		{shopKey, "&roles=owner", nil}, // of an organization
		{blogKey, "&roles=editor", nil},
		{otherKey, "&roles=editor", nil},
	} {
		if got := holders(tc.headers, tc.query); !slices.Equal(got, tc.want) {
			t.Fatalf("%s: %v, want %v", tc.query, got, tc.want)
		}
	}
	want(c.do("GET", "/v1/access/users", shopKey, ""), http.StatusBadRequest, "")
	want(c.do("GET", "/v1/access/users?roles=Not+A+Role", shopKey, ""), http.StatusBadRequest, "")
	want(c.do("GET", "/v1/access/users?roles=editor", map[string]string{rpc.AppHeader: shop.id}, ""), http.StatusUnauthorized, "")
	ok("POST", "/v1/apps/"+shop.id+"/users/"+grace+":disable", admin(), `{}`)
	if got := holders(shopKey, "&roles=viewer"); got != nil {
		t.Fatalf("who may not sign in: %v", got)
	}
	ok("POST", "/v1/apps/"+shop.id+"/users/"+grace+":enable", admin(), `{}`)

	// The apps of a pool share its organizations; another pool sees none.
	if got := ok("GET", "/v1/organizations/"+acme, blogKey, "").body["name"]; got != "Acme" {
		t.Fatalf("name: %v", got)
	}
	for _, r := range []response{
		c.do("GET", "/v1/organizations/"+acme, otherKey, ""),
		c.do("GET", "/v1/organizations/"+acme+"/members", otherKey, ""),
		c.do("POST", "/v1/organizations/"+acme+":delete", otherKey, `{}`),
		c.do("POST", "/v1/organizations/"+acme+"/members/"+stranger+":set", otherKey, `{}`),
		c.do("GET", "/v1/organizations/nope", shopKey, ""),
	} {
		want(r, http.StatusNotFound, "ORGANIZATION_NOT_FOUND")
	}
	first := ok("GET", "/v1/organizations?page_size=1", shopKey, "")
	next, _ := first.body["nextPageToken"].(string)
	second := ok("GET", "/v1/organizations?page_size=1&page_token="+next, shopKey, "")
	if next == "" || first.body["organizations"].([]any)[0].(map[string]any)["organizationId"] != acme ||
		second.body["organizations"].([]any)[0].(map[string]any)["organizationId"] != globex {
		t.Fatalf("pages: %v %v", first.body, second.body)
	}
	if members := ok("GET", "/v1/organizations/"+acme+"/members", shopKey, "").body["members"].([]any); len(members) != 2 {
		t.Fatalf("members: %v", members)
	}
	ok("POST", "/v1/organizations/"+acme+":rename", shopKey, `{"name":"Acme Inc."}`)

	// A backend gets the refresh token that a browser keeps in a cookie.
	login := func(key map[string]string) (string, string) {
		r := ok("POST", "/v1/sessions:login", key, `{"identifier":"ada","password":"`+password+`"}`)
		return r.body["accessToken"].(string), r.body["refreshToken"].(string)
	}
	access, refresh := login(shopKey)
	claims := claimsOf(t, access)
	if !slices.Equal(stringsOf(claims["roles"]), []string{"editor"}) || claims["org_id"] != nil {
		t.Fatalf("claims: %v", claims)
	}
	mine := ok("GET", "/v1/me/organizations", map[string]string{rpc.AppHeader: shop.id, "Authorization": "Bearer " + access}, "")
	if all, _ := mine.body["organizations"].([]any); len(all) != 1 ||
		all[0].(map[string]any)["organization"].(map[string]any)["name"] != "Acme Inc." {
		t.Fatalf("my organizations: %v", mine.body)
	}
	// Roles are the app's own.
	if other, _ := login(blogKey); claimsOf(t, other)["roles"] != nil {
		t.Fatalf("another app's roles: %v", claimsOf(t, other))
	}

	switchTo := func(organization string) response {
		return c.do("POST", "/v1/sessions:refresh", shopKey, `{"refreshToken":"`+refresh+`"`+organization+`}`)
	}
	refreshed := func(organization string) map[string]any {
		t.Helper()
		r := want(switchTo(organization), http.StatusOK, "")
		refresh = r.body["refreshToken"].(string)
		return claimsOf(t, r.body["accessToken"].(string))
	}
	in := func(claims map[string]any, id string, roles ...string) {
		t.Helper()
		if claims["org_id"] != id || !slices.Equal(stringsOf(claims["org_roles"]), roles) {
			t.Fatalf("want %s %v: %v", id, roles, claims)
		}
	}
	out := func(claims map[string]any) {
		t.Helper()
		if claims["org_id"] != nil || claims["org_roles"] != nil {
			t.Fatalf("in an organization: %v", claims)
		}
	}
	toAcme := `,"organizationId":"` + acme + `"`
	in(refreshed(toAcme), acme, "billing:read", "owner")
	in(refreshed(""), acme, "billing:read", "owner")
	// A refusal leaves the refresh token usable.
	want(switchTo(`,"organizationId":"`+globex+`"`), http.StatusBadRequest, "NOT_A_MEMBER")
	want(switchTo(`,"organizationId":"nope"`), http.StatusBadRequest, "NOT_A_MEMBER")
	in(refreshed(""), acme, "billing:read", "owner")
	out(refreshed(`,"organizationId":""`))
	out(refreshed(""))

	// What changes shows at the next refresh.
	in(refreshed(toAcme), acme, "billing:read", "owner")
	ok("POST", "/v1/organizations/"+acme+"/members/"+ada+":set", shopKey, `{}`)
	in(refreshed(""), acme)
	ok("POST", "/v1/organizations/"+acme+"/members/"+ada+":remove", shopKey, `{}`)
	want(c.do("POST", "/v1/organizations/"+acme+"/members/"+ada+":remove", shopKey, `{}`), http.StatusBadRequest, "NOT_A_MEMBER")
	out(refreshed(""))
	ok("POST", "/v1/users/"+ada+":setRoles", shopKey, `{}`)
	if claims := refreshed(""); claims["roles"] != nil {
		t.Fatalf("roles taken back: %v", claims)
	}

	// A browser, whose refresh token is a cookie, switches the same way.
	page := map[string]string{rpc.AppHeader: shop.id, "Origin": appOrigin}
	ok("POST", "/v1/organizations/"+acme+"/members/"+ada+":set", shopKey, `{"roles":["owner"]}`)
	byPage := want(c.do("POST", "/v1/sessions:login", page, `{"identifier":"ada","password":"`+password+`"}`), http.StatusOK, "")
	kept := cookie(byPage, "__Host-ward_rt_"+shop.id)
	page["Cookie"] = kept.Name + "=" + kept.Value
	moved := want(c.do("POST", "/v1/sessions:refresh", page, `{"organizationId":"`+acme+`"}`), http.StatusOK, "")
	in(claimsOf(t, moved.body["accessToken"].(string)), acme, "owner")
	ok("POST", "/v1/organizations/"+acme+"/members/"+ada+":remove", shopKey, `{}`)

	// At ward's login page: roles in the ID token, and the same switch.
	ok("POST", "/v1/users/"+ada+":setRoles", shopKey, `{"roles":["editor"]}`)
	ok("POST", "/v1/organizations/"+globex+"/members/"+ada+":set", shopKey, `{"roles":["viewer"]}`)
	b := newBrowser(h)
	signedIn := b.send(b.send(shop.authorize(), nil).location(t).String(), passwordForm("ada", password))
	code := codeOf(t, b.send(signedIn.location(t).String(), nil), shop)
	tokens := b.send("/oauth2/token", shop.exchange(code)).json(t)
	if claims := claimsOf(t, tokens["id_token"].(string)); !slices.Equal(stringsOf(claims["roles"]), []string{"editor"}) {
		t.Fatalf("ID token: %v", claims)
	}
	again := url.Values{"grant_type": {"refresh_token"}, "client_id": {shop.id}, "refresh_token": {tokens["refresh_token"].(string)}}
	again.Set("organization", "nope")
	if r := b.send("/oauth2/token", again); r.json(t)["error"] != "invalid_request" {
		t.Fatalf("no organization: %s", r.text)
	}
	again.Set("organization", acme)
	if r := b.send("/oauth2/token", again); r.json(t)["error"] != "invalid_request" {
		t.Fatalf("not a member: %s", r.text)
	}
	again.Set("organization", globex)
	switched := b.send("/oauth2/token", again).json(t)
	in(claimsOf(t, switched["access_token"].(string)), globex, "viewer")

	// An organization deleted takes its memberships, not the sessions.
	ok("POST", "/v1/organizations/"+globex+":delete", shopKey, `{}`)
	again.Set("refresh_token", switched["refresh_token"].(string))
	again.Del("organization")
	out(claimsOf(t, b.send("/oauth2/token", again).json(t)["access_token"].(string)))
	if access := ok("GET", "/v1/users/"+ada+"/access", shopKey, "").body; access["organizations"] != nil &&
		len(access["organizations"].([]any)) != 0 {
		t.Fatalf("access: %v", access)
	}
	// A deleted user leaves organizations behind.
	ok("POST", "/v1/apps/"+shop.id+"/users/"+grace+":delete", admin(), `{}`)
	if members, _ := ok("GET", "/v1/organizations/"+acme+"/members", shopKey, "").body["members"].([]any); len(members) != 0 {
		t.Fatalf("members after a deletion: %v", members)
	}
}

// stringsOf reads a JSON array of strings.
func stringsOf(v any) []string {
	all, _ := v.([]any)
	out := make([]string, len(all))
	for i, s := range all {
		out[i], _ = s.(string)
	}
	return out
}
