//go:build integration

package e2e

import (
	"maps"
	"net/http"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/seal"
	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	"github.com/luminyra/ward/internal/port/gateway"
	"github.com/luminyra/ward/internal/port/rpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestAccountLifecycle(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	created := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`)
	appID, _ := created.body["appId"].(string)
	c.do("POST", "/v1/apps/"+appID+":setAllowedOrigins", admin(), `{"allowedOrigins":["`+appOrigin+`"]}`)
	links := c.do("POST", "/v1/apps/"+appID+":setEmailLinks", admin(),
		`{"verifyEmailUrl":"https://app.example.com/verify","resetPasswordUrl":"https://app.example.com/reset"}`)
	if links.status != http.StatusOK || links.body["resetPasswordUrl"] != "https://app.example.com/reset" {
		t.Fatalf("set links: %d %v", links.status, links.body)
	}
	if r := c.do("POST", "/v1/apps/"+appID+":setEmailLinks", admin(), `{"verifyEmailUrl":"javascript:alert(1)"}`); r.status != http.StatusBadRequest {
		t.Fatalf("a bad link: %d", r.status)
	}
	browser := map[string]string{"Origin": appOrigin, rpc.AppHeader: appID}
	with := func(extra map[string]string) map[string]string {
		out := map[string]string{"Origin": appOrigin, rpc.AppHeader: appID}
		maps.Copy(out, extra)
		return out
	}

	// Sign up, then confirm the address from the mailed link.
	if r := c.do("POST", "/v1/users:register", browser, `{"email":"ada@example.test","password":"`+password+`"}`); r.status != http.StatusOK {
		t.Fatalf("register: %d %v", r.status, r.body)
	}
	verifyToken := linkToken(t, h.waitMail(t, "ada@example.test", "Confirm your email address for Shop"), "https://app.example.com/verify")
	if r := c.do("POST", "/v1/users:verifyEmail", browser, `{"token":"`+verifyToken+`"}`); r.status != http.StatusBadRequest || reason(r) == "INVALID_TOKEN" {
		t.Fatalf("verify without the password: %d %v", r.status, r.body)
	}
	verify := `{"token":"` + verifyToken + `","password":"` + password + `"}`
	if r := c.do("POST", "/v1/users:verifyEmail", browser, verify); r.status != http.StatusOK {
		t.Fatalf("verify: %d %v", r.status, r.body)
	}
	if r := c.do("POST", "/v1/users:verifyEmail", browser, verify); r.status != http.StatusBadRequest || reason(r) != "INVALID_TOKEN" {
		t.Fatalf("a used link: %d %v", r.status, r.body)
	}

	// A browser signs in: the refresh token lives in an HttpOnly cookie.
	login := `{"identifier":"ada@example.test","password":"` + password + `"}`
	if r := c.do("POST", "/v1/sessions:login", browser, `{"identifier":"ada@example.test","password":"wrong password!!"}`); r.status != http.StatusUnauthorized ||
		reason(r) != "INVALID_LOGIN" {
		t.Fatalf("wrong password: %d %v", r.status, r.body)
	}
	signedIn := c.do("POST", "/v1/sessions:login", browser, login)
	cookieName := gateway.CookieName(uuid.MustParse(appID))
	first := cookie(signedIn, cookieName)
	if signedIn.status != http.StatusOK || first == nil || !first.HttpOnly || signedIn.body["refreshToken"] != nil || signedIn.body["accessToken"] == nil {
		t.Fatalf("browser login: %d %v %v", signedIn.status, signedIn.body, signedIn.header)
	}

	// The access token verifies against the published keys.
	verifier, err := seal.NewVerifier(seal.VerifierConfig{
		Issuer: issuer, Audience: []string{appID}, Keys: seal.JWKS(c.base+"/.well-known/jwks.json", seal.JWKSConfig{}),
	})
	if err != nil {
		t.Fatal(err)
	}
	claims, err := verifier.Verify(t.Context(), signedIn.body["accessToken"].(string))
	if err != nil || string(claims.Raw["email"]) != `"ada@example.test"` || string(claims.Raw["email_verified"]) != "true" {
		t.Fatalf("access token: %+v, %v", claims, err)
	}

	// Refreshing rotates the cookie. Within the reuse grace, 1s here, the
	// old cookie still works, as for a retry after a lost response; once
	// the grace has passed, replaying it ends the session.
	refreshed := c.do("POST", "/v1/sessions:refresh", with(map[string]string{"Cookie": cookieName + "=" + first.Value}), "")
	second := cookie(refreshed, cookieName)
	if refreshed.status != http.StatusOK || second == nil || second.Value == first.Value || refreshed.body["accessToken"] == nil {
		t.Fatalf("refresh: %d %v", refreshed.status, refreshed.body)
	}
	if retried := c.do("POST", "/v1/sessions:refresh", with(map[string]string{"Cookie": cookieName + "=" + first.Value}), ""); retried.status != http.StatusOK {
		t.Fatalf("a retry within the grace: %d %v", retried.status, retried.body)
	}
	time.Sleep(1100 * time.Millisecond)
	replayed := c.do("POST", "/v1/sessions:refresh", with(map[string]string{"Cookie": cookieName + "=" + first.Value}), "")
	if cleared := cookie(replayed, cookieName); replayed.status != http.StatusUnauthorized || cleared == nil || cleared.MaxAge >= 0 {
		t.Fatalf("replay: %d %v", replayed.status, replayed.header)
	}
	if r := c.do("POST", "/v1/sessions:refresh", with(map[string]string{"Cookie": cookieName + "=" + second.Value}), ""); r.status != http.StatusUnauthorized {
		t.Fatalf("the session survived a replayed token: %d", r.status)
	}

	// A backend signs in over gRPC and gets the refresh token itself.
	key := c.do("POST", "/v1/apps/"+appID+"/secretKeys", admin(), `{}`).body["secret"].(string)
	backend := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+key, rpc.ClientIPHeader, "203.0.113.9")
	sessions := sessionv1.NewSessionServiceClient(h.conn)
	tokens, err := sessions.Login(backend, &sessionv1.LoginRequest{Identifier: "ada@example.test", Password: password})
	if err != nil || tokens.GetRefreshToken() == "" {
		t.Fatalf("backend login: %v", err)
	}
	rotated, err := sessions.Refresh(backend, &sessionv1.RefreshRequest{RefreshToken: tokens.GetRefreshToken()})
	if err != nil || rotated.GetRefreshToken() == tokens.GetRefreshToken() {
		t.Fatalf("backend refresh: %v", err)
	}
	if _, err := sessions.Logout(backend, &sessionv1.LogoutRequest{RefreshToken: rotated.GetRefreshToken()}); err != nil {
		t.Fatal(err)
	}
	if _, err := sessions.Refresh(backend, &sessionv1.RefreshRequest{RefreshToken: rotated.GetRefreshToken()}); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("a logged-out session refreshed: %v", err)
	}

	// Resetting the password ends every session and changes the login.
	stillIn := c.do("POST", "/v1/sessions:login", browser, login)
	if r := c.do("POST", "/v1/users:requestPasswordReset", browser, `{"email":"ada@example.test"}`); r.status != http.StatusOK {
		t.Fatalf("request reset: %d", r.status)
	}
	if r := c.do("POST", "/v1/users:requestPasswordReset", browser, `{"email":"nobody@example.test"}`); r.status != http.StatusOK {
		t.Fatalf("an unknown address was revealed: %d", r.status)
	}
	resetToken := linkToken(t, h.waitMail(t, "ada@example.test", "Reset your Shop password"), "https://app.example.com/reset")
	if r := c.do("POST", "/v1/users:resetPassword", browser, `{"token":"`+resetToken+`","password":"short"}`); r.status != http.StatusBadRequest {
		t.Fatalf("weak password: %d", r.status)
	}
	const newPassword = "a much better password"
	if r := c.do("POST", "/v1/users:resetPassword", browser, `{"token":"`+resetToken+`","password":"`+newPassword+`"}`); r.status != http.StatusOK {
		t.Fatalf("reset: %d %v", r.status, r.body)
	}
	h.waitMail(t, "ada@example.test", "Your Shop password was changed")
	if r := c.do("POST", "/v1/sessions:refresh", with(map[string]string{"Cookie": cookieName + "=" + cookie(stillIn, cookieName).Value}), ""); r.status != http.StatusUnauthorized {
		t.Fatalf("a session survived the reset: %d", r.status)
	}
	if r := c.do("POST", "/v1/sessions:login", browser, login); r.status != http.StatusUnauthorized {
		t.Fatalf("the old password still works: %d", r.status)
	}
	final := c.do("POST", "/v1/sessions:login", browser, `{"identifier":"ada@example.test","password":"`+newPassword+`"}`)
	if final.status != http.StatusOK {
		t.Fatalf("the new password fails: %d", final.status)
	}
	if r := c.do("POST", "/v1/sessions:logout", with(map[string]string{"Cookie": cookieName + "=" + cookie(final, cookieName).Value}), ""); r.status != http.StatusOK ||
		cookie(r, cookieName) == nil || cookie(r, cookieName).MaxAge >= 0 {
		t.Fatalf("logout: %d %v", r.status, r.header)
	}

	h.secretsStayOutOfLogs(t, password, newPassword, key, verifyToken, resetToken, first.Value, second.Value, tokens.GetRefreshToken())
}
