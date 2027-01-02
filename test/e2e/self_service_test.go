//go:build integration

package e2e

import (
	"maps"
	"net/http"
	"slices"
	"strings"
	"testing"
	"uuid"

	"github.com/luminyra/cask/casktest"
	accountv1 "github.com/luminyra/ward/api/gen/go/ward/account/v1"
	"github.com/luminyra/ward/internal/port/gateway"
	"github.com/luminyra/ward/internal/port/rpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// shopWithAda sets up an app with every email link and a verified user, and
// returns its ID and a browser's headers.
func shopWithAda(t *testing.T, h *harness) (string, map[string]string) {
	t.Helper()
	c := h.c
	appID, _ := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`).body["appId"].(string)
	c.do("POST", "/v1/apps/"+appID+":setAllowedOrigins", admin(), `{"allowedOrigins":["`+appOrigin+`"]}`)
	links := c.do("POST", "/v1/apps/"+appID+":setEmailLinks", admin(), `{"verifyEmailUrl":"https://app.example.com/verify",`+
		`"resetPasswordUrl":"https://app.example.com/reset","changeEmailUrl":"https://app.example.com/email"}`)
	if links.status != http.StatusOK || links.body["changeEmailUrl"] != "https://app.example.com/email" {
		t.Fatalf("set links: %d %v", links.status, links.body)
	}
	browser := map[string]string{"Origin": appOrigin, rpc.AppHeader: appID}
	if r := c.do("POST", "/v1/users:register", browser, `{"email":"ada@example.test","password":"`+password+`"}`); r.status != http.StatusOK {
		t.Fatalf("register: %d %v", r.status, r.body)
	}
	verify := linkToken(t, h.waitMail(t, "ada@example.test", "Confirm your email address"), "https://app.example.com/verify")
	if r := c.do("POST", "/v1/users:verifyEmail", browser, `{"token":"`+verify+`","password":"`+password+`"}`); r.status != http.StatusOK {
		t.Fatalf("verify: %d %v", r.status, r.body)
	}
	return appID, browser
}

// signIn logs in from a browser and returns the headers of its later calls
// and its refresh cookie.
func signIn(t *testing.T, h *harness, appID, email, secret string) (map[string]string, string) {
	t.Helper()
	r := h.c.do("POST", "/v1/sessions:login", map[string]string{"Origin": appOrigin, rpc.AppHeader: appID},
		`{"identifier":"`+email+`","password":"`+secret+`"}`)
	name := gateway.CookieName(uuid.MustParse(appID))
	set := cookie(r, name)
	access, _ := r.body["accessToken"].(string)
	if r.status != http.StatusOK || set == nil || access == "" {
		t.Fatalf("sign in: %d %v", r.status, r.body)
	}
	return map[string]string{"Origin": appOrigin, rpc.AppHeader: appID, "Authorization": "Bearer " + access}, name + "=" + set.Value
}

func with(headers map[string]string, key, value string) map[string]string {
	out := maps.Clone(headers)
	out[key] = value
	return out
}

func TestSelfService(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	appID, browser := shopWithAda(t, h)
	laptop, laptopCookie := signIn(t, h, appID, "ada@example.test", password)
	phone, phoneCookie := signIn(t, h, appID, "ada@example.test", password)

	// A browser's preflight may ask to send the access token.
	preflight := c.do("OPTIONS", "/v1/me", map[string]string{"Origin": appOrigin, "Access-Control-Request-Method": "GET"}, "")
	if preflight.status != http.StatusNoContent || preflight.header.Get("Access-Control-Allow-Headers") != "Authorization, Content-Type, X-Invite-Code, X-Ward-App, X-Ward-For-App" {
		t.Fatalf("preflight: %d %v", preflight.status, preflight.header)
	}
	me := c.do("GET", "/v1/me", laptop, "")
	userID, _ := me.body["userId"].(string)
	if me.status != http.StatusOK || me.body["email"] != "ada@example.test" || me.body["emailVerified"] != true || !isUUID(userID) {
		t.Fatalf("profile: %d %v", me.status, me.body)
	}
	if r := c.do("GET", "/v1/me", browser, ""); r.status != http.StatusUnauthorized {
		t.Fatalf("a profile without signing in: %d", r.status)
	}
	if r := c.do("GET", "/v1/me", with(laptop, "Authorization", "Bearer a.b.c"), ""); r.status != http.StatusUnauthorized ||
		reason(r) != "INVALID_ACCESS_TOKEN" {
		t.Fatalf("a forged token: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/me:update", laptop, `{"displayName":"Ada"}`); r.status != http.StatusOK || r.body["displayName"] != "Ada" {
		t.Fatalf("update: %d %v", r.status, r.body)
	}

	// The list shows both devices and which one is asking.
	listed := c.do("GET", "/v1/me/sessions", laptop, "")
	all, _ := listed.body["sessions"].([]any)
	if listed.status != http.StatusOK || len(all) != 2 || all[0].(map[string]any)["current"] != true {
		t.Fatalf("sessions: %d %v", listed.status, listed.body)
	}
	if first := all[0].(map[string]any); first["userAgent"] != "e2e browser" || first["ipAddress"] == "" || first["lastUsedTime"] == "" {
		t.Fatalf("a session tells nothing of its device: %v", first)
	}
	phoneSession := all[1].(map[string]any)["sessionId"].(string)
	if r := c.do("POST", "/v1/me/sessions/"+phoneSession+":revoke", laptop, `{}`); r.status != http.StatusOK {
		t.Fatalf("revoke: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/me", phone, ""); r.status != http.StatusUnauthorized {
		t.Fatalf("a revoked device's access token still works here: %d", r.status)
	}
	// A refresh still carrying that rejected access token is judged by its
	// refresh token alone.
	if r := c.do("POST", "/v1/sessions:refresh", with(phone, "Cookie", phoneCookie), ""); r.status != http.StatusUnauthorized ||
		reason(r) != "INVALID_REFRESH_TOKEN" {
		t.Fatalf("a revoked device refreshed: %d %v", r.status, r.body)
	}
	refreshed := c.do("POST", "/v1/sessions:refresh", with(with(browser, "Authorization", "Bearer a.b.c"), "Cookie", laptopCookie), "")
	if refreshed.status != http.StatusOK || refreshed.body["refreshToken"] != nil {
		t.Fatalf("refresh with a stale access token: %d %v", refreshed.status, refreshed.body)
	}

	// Changing the password keeps this session and ends the others.
	tablet, _ := signIn(t, h, appID, "ada@example.test", password)
	const newPassword = "a much better password"
	if r := c.do("POST", "/v1/me:changePassword", laptop, `{"currentPassword":"not the password","newPassword":"`+newPassword+`"}`); r.status != http.StatusBadRequest ||
		reason(r) != "INVALID_PASSWORD" {
		t.Fatalf("a wrong current password: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/me:changePassword", laptop, `{"currentPassword":"`+password+`","newPassword":"`+newPassword+`"}`); r.status != http.StatusOK {
		t.Fatalf("change password: %d %v", r.status, r.body)
	}
	h.waitMail(t, "ada@example.test", "Your Shop password was changed")
	if r := c.do("GET", "/v1/me", laptop, ""); r.status != http.StatusOK {
		t.Fatalf("the current session ended: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/me", tablet, ""); r.status != http.StatusUnauthorized {
		t.Fatalf("another session survived: %d", r.status)
	}

	// Moving to another address takes the link sent there.
	if r := c.do("POST", "/v1/me:changeEmail", laptop, `{"newEmail":"countess@example.test","password":"`+newPassword+`"}`); r.status != http.StatusOK {
		t.Fatalf("change email: %d %v", r.status, r.body)
	}
	h.waitMail(t, "ada@example.test", "Email change requested for Shop")
	moveToken := linkToken(t, h.waitMail(t, "countess@example.test", "Confirm your new email address"), "https://app.example.com/email")
	if r := c.do("GET", "/v1/me", laptop, ""); r.body["email"] != "ada@example.test" {
		t.Fatalf("the address moved before it was confirmed: %v", r.body)
	}
	if r := c.do("POST", "/v1/users:confirmEmailChange", browser, `{"token":"`+moveToken+`"}`); r.status != http.StatusBadRequest || reason(r) == "INVALID_TOKEN" {
		t.Fatalf("confirm without the password: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/me:confirmEmailChange", laptop, `{"token":"`+moveToken+`"}`); r.status != http.StatusOK {
		t.Fatalf("confirm: %d %v", r.status, r.body)
	}
	h.waitMail(t, "ada@example.test", "Your Shop email address was changed")
	if r := c.do("GET", "/v1/me", laptop, ""); r.body["email"] != "countess@example.test" {
		t.Fatalf("profile after the move: %v", r.body)
	}
	if r := c.do("POST", "/v1/sessions:login", browser, `{"identifier":"ada@example.test","password":"`+newPassword+`"}`); r.status != http.StatusUnauthorized {
		t.Fatalf("the former address still signs in: %d", r.status)
	}

	// Signing out everywhere, then deleting the account.
	other, _ := signIn(t, h, appID, "countess@example.test", newPassword)
	if r := c.do("POST", "/v1/me/sessions:revokeAll", laptop, `{}`); r.status != http.StatusOK {
		t.Fatalf("revoke all: %d %v", r.status, r.body)
	}
	for _, device := range []map[string]string{laptop, other} {
		if r := c.do("GET", "/v1/me", device, ""); r.status != http.StatusUnauthorized {
			t.Fatalf("a session survived revokeAll: %d", r.status)
		}
	}
	last, _ := signIn(t, h, appID, "countess@example.test", newPassword)
	// The history tells what happened, and from where.
	history := c.do("GET", "/v1/me/events?pageSize=200", last, "")
	var kinds []string
	for _, e := range history.body["events"].([]any) {
		kinds = append(kinds, e.(map[string]any)["type"].(string))
	}
	for _, kind := range []string{"registered", "email_verified", "signed_in", "session_revoked", "password_rejected",
		"password_changed", "email_change_requested", "email_changed", "sessions_revoked"} {
		if !slices.Contains(kinds, kind) {
			t.Errorf("no %s in %v", kind, kinds)
		}
	}
	if newest := history.body["events"].([]any)[0].(map[string]any); newest["type"] != "signed_in" ||
		newest["userAgent"] != "e2e browser" || !strings.HasPrefix(newest["ipAddress"].(string), "198.18.") {
		t.Fatalf("newest event: %v", newest)
	}
	if r := c.do("POST", "/v1/me:delete", last, `{"password":"`+newPassword+`"}`); r.status != http.StatusOK {
		t.Fatalf("delete: %d %v", r.status, r.body)
	}
	h.waitMail(t, "countess@example.test", "Your Shop account was deleted")
	if r := c.do("GET", "/v1/me", last, ""); r.status != http.StatusUnauthorized {
		t.Fatalf("a deleted account's token works: %d", r.status)
	}
	if r := c.do("POST", "/v1/sessions:login", browser, `{"identifier":"countess@example.test","password":"`+newPassword+`"}`); r.status != http.StatusUnauthorized {
		t.Fatalf("a deleted account signs in: %d", r.status)
	}

	h.secretsStayOutOfLogs(t, password, newPassword, moveToken, laptop["Authorization"][len("Bearer "):])
}

func TestOperatorManagesUsersAndApps(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	appID, browser := shopWithAda(t, h)
	ada, _ := signIn(t, h, appID, "ada@example.test", password)
	key, _ := c.do("POST", "/v1/apps/"+appID+"/secretKeys", admin(), `{}`).body["secret"].(string)
	backend := map[string]string{"Authorization": "Bearer " + key}
	users := "/v1/apps/" + appID + "/users"

	listed := c.do("GET", users+"?email=ADA@example.test", admin(), "")
	found, _ := listed.body["users"].([]any)
	if listed.status != http.StatusOK || len(found) != 1 {
		t.Fatalf("list: %d %v", listed.status, listed.body)
	}
	userID := found[0].(map[string]any)["userId"].(string)
	if r := c.do("GET", users+"/"+userID, admin(), ""); r.status != http.StatusOK || r.body["email"] != "ada@example.test" {
		t.Fatalf("get: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/users/"+userID, backend, ""); r.status != http.StatusOK || r.body["email"] != "ada@example.test" {
		t.Fatalf("a backend's lookup: %d %v", r.status, r.body)
	}
	for name, headers := range map[string]map[string]string{"the user": ada, "a backend": backend} {
		if r := c.do("GET", users, headers, ""); r.status != http.StatusForbidden {
			t.Errorf("%s listed users: %d", name, r.status)
		}
	}
	// A secret key has no business in a browser, though an access token does.
	if r := c.do("GET", "/v1/users/"+userID, with(browser, "Authorization", "Bearer "+key), ""); r.status != http.StatusForbidden ||
		reason(r) != "CREDENTIAL_NOT_ALLOWED" {
		t.Fatalf("a secret key from a browser: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/me", admin(), ""); r.status != http.StatusForbidden {
		t.Fatalf("the operator has a profile: %d", r.status)
	}

	events := c.do("GET", users+"/"+userID+"/events", admin(), "")
	if found, _ := events.body["events"].([]any); events.status != http.StatusOK || len(found) < 3 {
		t.Fatalf("the user's history: %d %v", events.status, events.body)
	}
	if r := c.do("POST", users+"/"+userID+":disable", admin(), `{}`); r.status != http.StatusOK || r.body["disabled"] != true {
		t.Fatalf("disable: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/me", ada, ""); r.status != http.StatusUnauthorized {
		t.Fatalf("a disabled user's session works: %d", r.status)
	}
	login := `{"identifier":"ada@example.test","password":"` + password + `"}`
	if r := c.do("POST", "/v1/sessions:login", browser, login); r.status != http.StatusForbidden || reason(r) != "ACCOUNT_DISABLED" {
		t.Fatalf("a disabled user signed in: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/sessions:login", browser, `{"identifier":"ada@example.test","password":"not the password"}`); reason(r) != "INVALID_LOGIN" {
		t.Fatalf("a wrong password tells of the account: %d %v", r.status, r.body)
	}
	if r := c.do("POST", users+"/"+userID+":enable", admin(), `{}`); r.status != http.StatusOK || r.body["disabled"] == true {
		t.Fatalf("enable: %d %v", r.status, r.body)
	}
	signIn(t, h, appID, "ada@example.test", password)
	if r := c.do("POST", users+"/"+userID+":delete", admin(), `{}`); r.status != http.StatusOK {
		t.Fatalf("delete: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/users/"+userID, backend, ""); r.status != http.StatusNotFound || reason(r) != "USER_NOT_FOUND" {
		t.Fatalf("a deleted user: %d %v", r.status, r.body)
	}

	// The app words an email itself.
	templates := "/v1/apps/" + appID + "/mailTemplates"
	if r := c.do("GET", templates, admin(), ""); r.status != http.StatusOK || len(r.body["templates"].([]any)) != 16 {
		t.Fatalf("templates: %d %v", r.status, r.body)
	}
	if r := c.do("POST", templates+"/verify_email:set", admin(), `{"subject":"欢迎","text":"没有链接"}`); r.status != http.StatusBadRequest {
		t.Fatalf("a template without its link: %d %v", r.status, r.body)
	}
	if r := c.do("POST", templates+"/newsletter:set", admin(), `{"subject":"s","text":"t"}`); r.status != http.StatusNotFound ||
		reason(r) != "MAIL_TEMPLATE_NOT_FOUND" {
		t.Fatalf("an unknown template: %d %v", r.status, r.body)
	}
	if r := c.do("POST", templates+"/verify_email:set", admin(), `{"subject":"欢迎加入 {{.AppName}}","text":"请打开 {{.Link}}"}`); r.status != http.StatusOK ||
		r.body["custom"] != true {
		t.Fatalf("set a template: %d %v", r.status, r.body)
	}
	c.do("POST", "/v1/users:register", browser, `{"email":"eve@example.test","password":"`+password+`"}`)
	linkToken(t, h.waitMail(t, "eve@example.test", "欢迎加入 Shop"), "https://app.example.com/verify")
	if r := c.do("POST", templates+"/verify_email:reset", admin(), `{}`); r.status != http.StatusOK || r.body["custom"] == true {
		t.Fatalf("reset a template: %d %v", r.status, r.body)
	}

	// gRPC reaches the account service too.
	c.do("POST", "/v1/users:register", browser, `{"email":"bob@example.test","password":"`+password+`"}`)
	bob, _ := signIn(t, h, appID, "bob@example.test", password)
	account := accountv1.NewAccountServiceClient(h.conn)
	outgoing := metadata.AppendToOutgoingContext(t.Context(), "authorization", bob["Authorization"])
	profile, err := account.GetProfile(outgoing, &accountv1.GetProfileRequest{})
	if err != nil || profile.GetEmail() != "bob@example.test" {
		t.Fatalf("gRPC profile: %v", err)
	}

	if r := c.do("POST", "/v1/apps/"+appID+":rename", admin(), `{"name":"Store"}`); r.status != http.StatusOK || r.body["name"] != "Store" {
		t.Fatalf("rename: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/apps/"+appID+":delete", admin(), `{"confirmName":"Shop"}`); r.status != http.StatusBadRequest {
		t.Fatalf("delete under the former name: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/apps/"+appID+":delete", admin(), `{"confirmName":"Store"}`); r.status != http.StatusOK {
		t.Fatalf("delete the app: %d %v", r.status, r.body)
	}
	// Everything the app had is gone at once, caches included.
	if r := c.do("GET", "/v1/users/"+userID, backend, ""); r.status != http.StatusUnauthorized {
		t.Fatalf("a deleted app's key works: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/me", bob, ""); r.status != http.StatusForbidden && r.status != http.StatusUnauthorized {
		t.Fatalf("a deleted app's user: %d", r.status)
	}
	if _, err := account.GetProfile(outgoing, &accountv1.GetProfileRequest{}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("a deleted app's user over gRPC: %v", err)
	}
	if r := c.do("GET", "/v1/apps/"+appID, admin(), ""); r.status != http.StatusNotFound {
		t.Fatalf("the app is still there: %d", r.status)
	}
}

// Users with a role in the console's app administer ward with their access
// tokens, from a browser too, and act for any app.
func TestSignedInOperators(t *testing.T) {
	t.Parallel()
	dsn := casktest.URL(t, "WARD_TEST_DATABASE_URL")
	first := startReplica(t, issuer, dsn)
	created := first.c.do("POST", "/v1/apps", admin(), `{"name":"Console"}`)
	consoleID, _ := created.body["appId"].(string)
	if created.status != http.StatusOK || consoleID == "" {
		t.Fatalf("console app: %d %v", created.status, created.body)
	}
	app := "/v1/apps/" + consoleID
	first.c.do("POST", app+":setAllowedOrigins", admin(), `{"allowedOrigins":["https://console.example.com"]}`)
	newUser := first.c.do("POST", app+"/users", admin(), `{"username":"root","password":"`+password+`"}`)
	rootID, _ := newUser.body["userId"].(string)
	if newUser.status != http.StatusOK || rootID == "" {
		t.Fatalf("create with a password: %d %v", newUser.status, newUser.body)
	}

	h := startReplica(t, issuer, dsn, "[console]\napp = \""+consoleID+"\"")
	c := h.c
	origin := map[string]string{"X-Ward-App": consoleID, "Origin": "https://console.example.com"}
	login := c.do("POST", "/v1/sessions:login", origin, `{"identifier":"root","password":"`+password+`"}`)
	token, _ := login.body["accessToken"].(string)
	if token == "" {
		t.Fatalf("sign in: %d %v", login.status, login.body)
	}
	root := with(origin, "Authorization", "Bearer "+token)
	if r := c.do("GET", "/v1/apps", root, ""); r.status != http.StatusForbidden {
		t.Fatalf("a user without the role: %d", r.status)
	}
	// The admin token gives the first administrator the role, acting for the app.
	if r := c.do("POST", "/v1/users/"+rootID+":setRoles", with(admin(), "X-Ward-For-App", consoleID), `{"roles":["ward.admin"]}`); r.status != http.StatusOK {
		t.Fatalf("grant: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/apps", root, ""); r.status != http.StatusOK {
		t.Fatalf("an administrator: %d %v", r.status, r.body)
	}
	shop := c.do("POST", "/v1/apps", root, `{"name":"Shop"}`)
	shopID, _ := shop.body["appId"].(string)
	forShop := with(root, "X-Ward-For-App", shopID)
	org := c.do("POST", "/v1/organizations", forShop, `{"name":"Acme"}`)
	if org.status != http.StatusOK {
		t.Fatalf("acting for an app: %d %v", org.status, org.body)
	}
	if r := c.do("GET", "/v1/organizations", root, ""); r.status != http.StatusForbidden {
		t.Errorf("acting for none: %d", r.status)
	}
	ada, _ := c.do("POST", "/v1/apps/"+shopID+"/users", root, `{"username":"ada","password":"`+password+`"}`).body["userId"].(string)
	if r := c.do("POST", "/v1/apps/"+shopID+"/users/"+ada+":setPassword", root, `{"password":"short"}`); r.status != http.StatusBadRequest {
		t.Errorf("a short password: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/apps/"+shopID+"/users/"+ada+":setPassword", root, `{"password":"another battery staple"}`); r.status != http.StatusOK {
		t.Errorf("set a password: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/sessions:login", map[string]string{"X-Ward-App": shopID}, `{"identifier":"ada","password":"another battery staple"}`); r.status != http.StatusOK {
		t.Errorf("sign in with it: %d %v", r.status, r.body)
	}

	preflight := c.do("OPTIONS", "/v1/apps/"+shopID+"/webhooks/x", map[string]string{"Origin": "https://console.example.com", "Access-Control-Request-Method": "PATCH"}, "")
	if preflight.status != http.StatusNoContent || !strings.Contains(preflight.header.Get("Access-Control-Allow-Methods"), "PATCH") ||
		!strings.Contains(preflight.header.Get("Access-Control-Allow-Headers"), "X-Ward-For-App") {
		t.Errorf("preflight: %d %v", preflight.status, preflight.header)
	}

	// Taking the role away takes effect at once, with another administrator
	// left.
	second, _ := c.do("POST", app+"/users", admin(), `{"username":"second","password":"`+password+`"}`).body["userId"].(string)
	if r := c.do("POST", "/v1/users/"+second+":setRoles", with(admin(), "X-Ward-For-App", consoleID), `{"roles":["ward.admin"]}`); r.status != http.StatusOK {
		t.Fatalf("a second administrator: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/users/"+rootID+":setRoles", with(root, "X-Ward-For-App", consoleID), `{"roles":[]}`); r.status != http.StatusOK {
		t.Fatalf("give up the role: %d %v", r.status, r.body)
	}
	if r := c.do("GET", "/v1/apps", root, ""); r.status != http.StatusForbidden {
		t.Errorf("without the role: %d", r.status)
	}
	if r := c.do("GET", "/v1/organizations", forShop, ""); r.status != http.StatusForbidden || reason(r) != "NOT_AN_OPERATOR" {
		t.Errorf("acting for an app without it: %d %v", r.status, r.body)
	}
}
