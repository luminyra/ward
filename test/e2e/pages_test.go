//go:build integration

package e2e

import (
	"html"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/luminyra/ward/internal/port/rpc"
)

var links = regexp.MustCompile(`href="([^"]+)"`)

// linkOn returns the URL of the page's link to the path.
func linkOn(t *testing.T, r pageResponse, path string) string {
	t.Helper()
	for _, found := range links.FindAllStringSubmatch(r.text, -1) {
		if to := html.UnescapeString(found[1]); strings.HasPrefix(to, issuer+path+"?") {
			return to
		}
	}
	t.Fatalf("no link to %s: %d %s", path, r.status, r.text)
	return ""
}

// shows checks the status of a page and that it says each of the texts.
func (r pageResponse) shows(t *testing.T, status int, texts ...string) {
	t.Helper()
	for _, text := range texts {
		if r.status != status || !strings.Contains(r.text, text) {
			t.Fatalf("want %d with %q: %d %s", status, text, r.status, r.text)
		}
	}
}

func newPassword(password string) url.Values {
	return url.Values{"password": {password}, "repeat_password": {password}}
}

func signUpForm(identifier, password string) url.Values {
	form := newPassword(password)
	form.Set("identifier", identifier)
	return form
}

// An app without kinds to sign up with makes no accounts: the login page says
// so in place of the link, and neither its form nor the API makes one.
func TestClosedSignUp(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	shop := newClient(t, h, "Shop", "")
	b := newBrowser(h)
	login := b.send(shop.authorize(), nil).location(t).String()
	signUp := linkOn(t, b.send(login, nil), "/oauth2/signup")
	if r := c.do("POST", "/v1/apps/"+shop.id+":setSignUp", admin(), `{"identifiers":[]}`); r.status != http.StatusOK {
		t.Fatalf("closing sign-up: %d %v", r.status, r.body)
	}
	page := b.send(login, nil)
	page.shows(t, http.StatusOK, "No account? Ask an administrator for one.", "Then you go back to ", `src="https://images.luminyra.dev/luminyra/assets/sha256/`)
	if strings.Contains(page.text, "/oauth2/signup") {
		t.Error("the page offers to sign up")
	}
	b.send(signUp, signUpForm("ada@example.test", password)).shows(t, http.StatusBadRequest, "This link is not valid.")
	if r := c.do("POST", "/v1/users:register", map[string]string{"X-Ward-App": shop.id}, `{"email":"ada@example.test","password":"`+password+`"}`); r.status != http.StatusBadRequest {
		t.Errorf("registering: %d %v", r.status, r.body)
	}
	if r := b.send("/oauth2/picture.webp", nil); r.status != http.StatusTemporaryRedirect || !strings.HasPrefix(r.header.Get("Location"), "https://images.luminyra.dev/luminyra/assets/sha256/") {
		t.Errorf("the picture: %d %v", r.status, r.header)
	}
}

// An app that signs its users in at ward needs no pages of its own to sign
// them up, verify their addresses or reset their passwords: its emails link
// to ward's.
func TestAccountPages(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	shop := newClient(t, h, "Shop", "")
	b := newBrowser(h)
	login := b.send(shop.authorize(), nil).location(t).String()
	page := b.send(login, nil)
	signUp, forgot := linkOn(t, page, "/oauth2/signup"), linkOn(t, page, "/oauth2/forgot-password")

	b.send(signUp, nil).shows(t, http.StatusOK, "Create an account", `name="repeat_password"`, "<label>Email")
	if r := b.send(signUp, signUpForm("ada@example.test", password), "Origin", "https://evil.test"); r.status != http.StatusForbidden {
		t.Fatalf("another site's post: %d", r.status)
	}
	mismatched := signUpForm("ada@example.test", password)
	mismatched.Set("repeat_password", password+"x")
	b.send(signUp, mismatched).shows(t, http.StatusBadRequest, "The passwords do not match.", `value="ada@example.test"`)
	b.send(signUp, signUpForm("ada@example.test", "short")).shows(t, http.StatusBadRequest, "Password")
	b.send(signUp, signUpForm("ada@example.test", "short"), "Accept-Language", "zh-CN").shows(t, http.StatusBadRequest, "密码")
	registered := b.send(signUp, signUpForm("ada@example.test", password))
	registered.shows(t, http.StatusOK, "Check ada@example.test for an email from Shop")

	verify := issuer + "/oauth2/verify-email"
	token := linkToken(t, h.waitMail(t, "ada@example.test", "Confirm your email address for Shop"), verify)
	link := verify + "?" + url.Values{"client_id": {shop.id}, "token": {token}}.Encode()
	// Opening the link, as a mail scanner does, uses nothing up.
	b.send(link, nil)
	b.send(link, nil).shows(t, http.StatusOK, "Verify my email address", `value="`+token+`"`)
	action := verify + "?client_id=" + shop.id
	b.send(action, url.Values{"token": {token}}).shows(t, http.StatusBadRequest, "Password", `value="`+token+`"`)
	b.send(action, url.Values{"token": {token}, "password": {password}}).shows(t, http.StatusOK, "Your email address is verified.")
	// A link used up offers another.
	b.send(action, url.Values{"token": {token}}).shows(t, http.StatusBadRequest, "Invalid or expired link.", `value="resend"`)
	b.send(action, url.Values{"action": {"resend"}, "email": {"ada@example.test"}}).shows(t, http.StatusOK, "still needs verifying")

	// An address with an account reads the same, and its owner is told.
	again := b.send(signUp, signUpForm("ada@example.test", password))
	if again.status != registered.status || !strings.Contains(again.text, "Check ada@example.test for an email from Shop") {
		t.Fatalf("a taken address: %d %s", again.status, again.text)
	}
	h.waitMail(t, "ada@example.test", "Sign-up attempt for Shop")

	// The owner of an address that someone else signed up with takes the
	// account, whose earlier password and sessions end.
	other := newBrowser(h)
	other.send(signUp, signUpForm("owner@example.test", password))
	session := other.send(login, passwordForm("owner@example.test", password)).location(t).String()
	codeOf(t, other.send(session, nil), shop)
	taken := linkToken(t, h.waitMail(t, "owner@example.test", "Confirm your email address for Shop"), verify)
	newBrowser(h).send(action, url.Values{"token": {taken}, "action": {"discard"}}).shows(t, http.StatusOK, "the earlier password no longer works")
	if to := other.send(session, nil).location(t); to.Path != "/oauth2/login" {
		t.Fatalf("the earlier sign-on still leads to %s", to)
	}
	other.send(login, passwordForm("owner@example.test", password)).shows(t, http.StatusUnauthorized, "Sign in to Shop")
	codeOf(t, b.send(b.send(login, passwordForm("ada@example.test", password)).location(t).String(), nil), shop)

	// A forgotten password.
	b = newBrowser(h)
	b.send(forgot, nil).shows(t, http.StatusOK, "Reset your password")
	b.send(forgot, url.Values{"email": {"nobody@example.test"}}).shows(t, http.StatusOK, "If nobody@example.test has an account")
	b.send(forgot, url.Values{"email": {"ada@example.test"}}).shows(t, http.StatusOK, "If ada@example.test has an account")
	reset := issuer + "/oauth2/reset-password"
	token = linkToken(t, h.waitMail(t, "ada@example.test", "Reset your Shop password"), reset)
	b.send(reset+"?client_id="+shop.id+"&token="+url.QueryEscape(token), nil).shows(t, http.StatusOK, "Set a new password")
	action = reset + "?client_id=" + shop.id
	const fresh = "another correct horse battery"
	form := newPassword("short")
	form.Set("token", token)
	b.send(action, form).shows(t, http.StatusBadRequest, "Password", `value="`+token+`"`)
	form = newPassword(fresh)
	form.Set("token", token)
	b.send(action, form).shows(t, http.StatusOK, "Your password is set. Go back to Shop and sign in.")
	// A link used up has no form left.
	if r := b.send(action, form); r.status != http.StatusBadRequest || strings.Contains(r.text, `name="password"`) {
		t.Fatalf("a used reset link: %d %s", r.status, r.text)
	}
	codeOf(t, b.send(b.send(login, passwordForm("ada@example.test", fresh)).location(t).String(), nil), shop)

	// Moving to another address, asked for through the API.
	in := c.do("POST", "/v1/sessions:login", map[string]string{rpc.AppHeader: shop.id},
		`{"identifier":"ada@example.test","password":"`+fresh+`"}`)
	access, _ := in.body["accessToken"].(string)
	me := map[string]string{rpc.AppHeader: shop.id, "Authorization": "Bearer " + access}
	if r := c.do("POST", "/v1/me:changeEmail", me, `{"newEmail":"ada@new.test","password":"`+fresh+`"}`); r.status != http.StatusOK {
		t.Fatalf("change email: %d %v", r.status, r.body)
	}
	confirm := issuer + "/oauth2/confirm-email"
	token = linkToken(t, h.waitMail(t, "ada@new.test", "Confirm your new email address for Shop"), confirm)
	b.send(confirm+"?client_id="+shop.id+"&token="+url.QueryEscape(token), nil).shows(t, http.StatusOK, "Confirm your new email")
	newBrowser(h).send(confirm+"?client_id="+shop.id, url.Values{"token": {token}}).shows(t, http.StatusBadRequest, "Password", `value="`+token+`"`)
	// This browser is signed in to the account; another takes the password.
	b.send(confirm+"?client_id="+shop.id, url.Values{"token": {token}}).shows(t, http.StatusOK, "Your email address is changed.")
	if r := c.do("POST", "/v1/me:changeEmail", me, `{"newEmail":"ada@newer.test","password":"`+fresh+`"}`); r.status != http.StatusOK {
		t.Fatalf("change email: %d %v", r.status, r.body)
	}
	token = linkToken(t, h.waitMail(t, "ada@newer.test", "Confirm your new email address for Shop"), confirm)
	newBrowser(h).send(confirm+"?client_id="+shop.id, url.Values{"token": {token}, "password": {fresh}}).shows(t, http.StatusOK, "Your email address is changed.")

	// Usernames sign straight in, and say when they are taken.
	if r := c.do("POST", "/v1/apps/"+shop.id+":setSignUp", admin(), `{"identifiers":["email","username"]}`); r.status != http.StatusOK {
		t.Fatalf("sign-up by username: %d %v", r.status, r.body)
	}
	b = newBrowser(h)
	b.send(signUp, nil).shows(t, http.StatusOK, "Email or username")
	codeOf(t, b.send(b.send(signUp, signUpForm("grace", password)).location(t).String(), nil), shop)
	newBrowser(h).send(signUp, signUpForm("grace", password)).shows(t, http.StatusConflict, "The username is taken.")

	// An app of usernames alone says so of an empty one.
	c.do("POST", "/v1/apps/"+shop.id+":setSignUp", admin(), `{"identifiers":["username"]}`)
	newBrowser(h).send(signUp, signUpForm(" ", password)).shows(t, http.StatusBadRequest, "Username is required")

	// An app that takes no passwords has neither page.
	if r := c.do("POST", "/v1/apps/"+shop.id+":setSignIn", admin(), `{"methods":["code"]}`); r.status != http.StatusBadRequest {
		t.Fatalf("usernames by code: %d %v", r.status, r.body)
	}
	c.do("POST", "/v1/apps/"+shop.id+":setSignUp", admin(), `{"identifiers":["email"]}`)
	c.do("POST", "/v1/apps/"+shop.id+":setSignIn", admin(), `{"methods":["code"]}`)
	for _, gone := range []string{signUp, forgot} {
		b.send(gone, nil).shows(t, http.StatusBadRequest, "This link is not valid.")
	}
	b.send("/oauth2/reset-password?client_id=nope&token=x", nil).shows(t, http.StatusBadRequest, "This link is not valid.")
	h.secretsStayOutOfLogs(t, password, fresh, token)
}
