//go:build integration

package e2e

import (
	"maps"
	"net/http"
	"strings"
	"testing"

	sessionv1 "github.com/luminyra/ward/api/gen/go/ward/session/v1"
	"github.com/luminyra/ward/internal/port/rpc"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

// Errors and emails come in the language the request asks for.
func TestLanguages(t *testing.T) {
	t.Parallel()
	h := start(t)
	c := h.c
	created := c.do("POST", "/v1/apps", admin(), `{"name":"Shop"}`)
	appID, _ := created.body["appId"].(string)
	c.do("POST", "/v1/apps/"+appID+":setAllowedOrigins", admin(), `{"allowedOrigins":["`+appOrigin+`"]}`)
	c.do("POST", "/v1/apps/"+appID+":setEmailLinks", admin(), `{"verifyEmailUrl":"https://app.example.com/verify"}`)
	browser := map[string]string{"Origin": appOrigin, rpc.AppHeader: appID, "Accept-Language": "zh-CN,zh;q=0.9,en;q=0.8"}

	register := func(email string, header map[string]string) {
		t.Helper()
		if r := c.do("POST", "/v1/users:register", header, `{"email":"`+email+`","password":"`+password+`"}`); r.status != http.StatusOK {
			t.Fatalf("register: %d %v", r.status, r.body)
		}
	}
	detail := func(r response, want string) {
		t.Helper()
		if got, _ := r.body["detail"].(string); !strings.Contains(got, want) {
			t.Errorf("got %d %v, want %q", r.status, r.body, want)
		}
	}

	register("ada@example.test", browser)
	h.waitMail(t, "ada@example.test", "请确认你在 Shop 的邮箱地址")

	// A business error, a validation error with a field label, and an error
	// of the gateway's own.
	detail(c.do("POST", "/v1/sessions:login", browser, `{"identifier":"ada@example.test","password":"wrong password!!"}`), "账号或密码错误。")
	detail(c.do("POST", "/v1/users:register", browser, `{"email":"nope","password":"`+password+`"}`), "邮箱必须是有效的邮箱地址")
	elsewhere := maps.Clone(browser)
	elsewhere["Origin"] = "https://evil.example.net"
	detail(c.do("POST", "/v1/sessions:login", elsewhere, `{}`), "不允许的请求来源。")

	// Native gRPC, by the accept-language metadata.
	key := c.do("POST", "/v1/apps/"+appID+"/secretKeys", admin(), `{}`).body["secret"].(string)
	ctx := metadata.AppendToOutgoingContext(t.Context(), "authorization", "Bearer "+key, "accept-language", "zh-CN")
	_, err := sessionv1.NewSessionServiceClient(h.conn).Login(ctx, &sessionv1.LoginRequest{Identifier: "ada@example.test", Password: "wrong password!!"})
	if got := status.Convert(err).Message(); got != "账号或密码错误。" {
		t.Errorf("gRPC: %q", got)
	}

	// An app's own wording wins over ward's, whatever the language.
	if r := c.do("POST", "/v1/apps/"+appID+"/mailTemplates/verify_email:set", admin(),
		`{"subject":"Welcome to {{.AppName}}","text":"Open {{.Link}}"}`); r.status != http.StatusOK {
		t.Fatalf("set template: %d %v", r.status, r.body)
	}
	register("grace@example.test", browser)
	h.waitMail(t, "grace@example.test", "Welcome to Shop")

	// A refused template names its placeholders in the reader's language.
	zh := maps.Clone(admin())
	zh["Accept-Language"] = "zh-CN"
	detail(c.do("POST", "/v1/apps/"+appID+"/mailTemplates/verify_email:set", zh,
		`{"subject":"x","text":"{{.Nope}} {{.Link}}"}`), "邮件正文只能使用这些占位符：{{.AppName}}")
}
