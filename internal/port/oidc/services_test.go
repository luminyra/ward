package oidc

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/luminyra/ward/internal/port/rpc"
)

type fakeServices struct{ supported bool }

func (f fakeServices) Supported() bool { return f.supported }
func (fakeServices) Issue(_ context.Context, id, secret, audience, scope string) (string, time.Duration, []string, error) {
	switch {
	case id == "boom":
		return "", 0, nil, errors.New("database down")
	case secret != "s3cret":
		return "", 0, nil, errors.New("invalid_client")
	case audience == "lark":
		return "", 0, nil, errors.New("invalid_target")
	}
	var scopes []string
	if scope != "" {
		scopes = []string{scope}
	}
	return "token-" + id + "-" + audience, 5 * time.Minute, scopes, nil
}

func TestServiceToken(t *testing.T) {
	p, f := setup(t)
	p.Services = fakeServices{true}
	call := func(form url.Values, basic []string, origin string) (*httptest.ResponseRecorder, map[string]any) {
		r := post(tokenPath, form)
		if basic != nil {
			r.SetBasicAuth(basic[0], basic[1])
		}
		if origin != "" {
			r.Header.Set("Origin", origin)
		}
		w := httptest.NewRecorder()
		p.token(w, r.WithContext(rpc.WithRequest(r, p.Messages)))
		var body map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &body)
		return w, body
	}
	grant := func(extra ...string) url.Values {
		q := url.Values{"grant_type": {"client_credentials"}}
		for i := 0; i+1 < len(extra); i += 2 {
			q.Set(extra[i], extra[i+1])
		}
		return q
	}
	w, body := call(grant("audience", "ward", "scope", "x"), []string{"coffer", "s3cret"}, "")
	if w.Code != 200 || body["access_token"] != "token-coffer-ward" || body["expires_in"] != 300.0 || body["scope"] != "x" {
		t.Fatal(w.Code, body)
	}
	w, body = call(grant("client_id", "coffer", "client_secret", "s3cret"), nil, "")
	if w.Code != 200 || body["access_token"] != "token-coffer-" {
		t.Fatal(w.Code, body)
	}
	for _, tc := range []struct {
		form   url.Values
		basic  []string
		origin string
		status int
		code   string
	}{
		{grant(), []string{"coffer", "wrong"}, "", 401, "invalid_client"},
		{grant("audience", "lark"), []string{"coffer", "s3cret"}, "", 400, "invalid_target"},
		{grant(), []string{"coffer", "s3cret"}, "https://shop.test", 400, "invalid_request"},
		{grant("client_secret", "s3cret"), []string{"coffer", "s3cret"}, "", 400, "invalid_request"},
		{url.Values{"grant_type": {"client_credentials"}, "scope": {"a", "b"}}, []string{"coffer", "s3cret"}, "", 400, "invalid_request"},
		{grant(), []string{"boom", "s3cret"}, "", 500, ""},
		{grant(), []string{"%zz", "s3cret"}, "", 400, "invalid_request"},
	} {
		w, body := call(tc.form, tc.basic, tc.origin)
		if w.Code != tc.status || tc.code != "" && body["error"] != tc.code {
			t.Error(tc.form, w.Code, body)
		}
	}
	f.deny = true
	if w, _ := call(grant(), []string{"coffer", "s3cret"}, ""); w.Code != http.StatusTooManyRequests {
		t.Fatal(w.Code)
	}
	f.deny = false

	// The grant shows in discovery only when there are services.
	if !slices.Contains(p.grantTypes(), "client_credentials") {
		t.Fatal(p.grantTypes())
	}
	p.Services = fakeServices{false}
	if slices.Contains(p.grantTypes(), "client_credentials") {
		t.Fatal("advertised without services")
	}
	// Without services, the grant is not known.
	w, body = call(grant(), []string{"coffer", "s3cret"}, "")
	if w.Code == 200 {
		t.Fatal(w.Code, body)
	}
}
