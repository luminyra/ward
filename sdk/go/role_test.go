package ward_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/luminyra/seal"
	ward "github.com/luminyra/ward/sdk/go"
)

// verified returns a context as a verifier leaves it for a user who is an
// editor in the app and an owner in org-1.
func verified(t *testing.T) context.Context {
	t.Helper()
	return seal.WithClaims(t.Context(), &seal.Claims{
		Subject: "user-1",
		Scopes:  []string{"orders.read"},
		Raw: map[string]json.RawMessage{
			"roles":     json.RawMessage(`["editor","billing:read"]`),
			"org_id":    json.RawMessage(`"org-1"`),
			"org_roles": json.RawMessage(`["owner"]`),
		},
	})
}

func TestHasRole(t *testing.T) {
	id, ok := ward.FromContext(verified(t))
	if !ok {
		t.Fatal("no identity")
	}
	for name, test := range map[string]struct{ got, want bool }{
		"a role":                      {id.HasRole("editor"), true},
		"one of several":              {id.HasRole("admin", "editor"), true},
		"another role":                {id.HasRole("admin"), false},
		"no role asked":               {id.HasRole(), false},
		"an organization role":        {id.HasOrganizationRole("org-1", "owner"), true},
		"another organization":        {id.HasOrganizationRole("org-2", "owner"), false},
		"another organization role":   {id.HasOrganizationRole("org-1", "admin"), false},
		"an app role in the org":      {id.HasOrganizationRole("org-1", "editor"), false},
		"no organization on the data": {ward.Identity{OrganizationRoles: []string{"owner"}}.HasOrganizationRole("", "owner"), false},
	} {
		if test.got != test.want {
			t.Errorf("%s: %v, want %v", name, test.got, test.want)
		}
	}
}

func TestRequireRole(t *testing.T) {
	ok := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusNoContent) })
	mux := http.NewServeMux()
	mux.Handle("GET /articles", ward.RequireRole("editor")(ok))
	mux.Handle("GET /users", ward.RequireRole("admin")(ok))
	org := func(r *http.Request) string { return r.PathValue("org") }
	mux.Handle("GET /orgs/{org}/members", ward.RequireOrganizationRole(org, "owner")(ok))

	for _, test := range []struct {
		path       string
		ctx        context.Context
		wantStatus int
	}{
		{"/articles", verified(t), http.StatusNoContent},
		{"/users", verified(t), http.StatusForbidden},
		{"/orgs/org-1/members", verified(t), http.StatusNoContent},
		{"/orgs/org-2/members", verified(t), http.StatusForbidden},
		{"/articles", t.Context(), http.StatusUnauthorized},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequestWithContext(test.ctx, http.MethodGet, test.path, nil))
		if rec.Code != test.wantStatus {
			t.Errorf("GET %s: %d, want %d", test.path, rec.Code, test.wantStatus)
		}
		if challenged := rec.Header().Get("WWW-Authenticate") != ""; challenged != (test.wantStatus == http.StatusUnauthorized) {
			t.Errorf("GET %s: challenge %v", test.path, challenged)
		}
	}
}

func TestAuthorize(t *testing.T) {
	for _, test := range []struct {
		name   string
		ctx    context.Context
		scopes []string
		want   error
	}{
		{"any signed-in user", verified(t), nil, nil},
		{"roles and a scope", verified(t), []string{"role:editor", "orders.read", "role:billing:read"}, nil},
		{"a role not held", verified(t), []string{"role:editor", "role:admin"}, seal.ErrForbidden},
		{"a scope not granted", verified(t), []string{"orders.write"}, seal.ErrForbidden},
		{"a role is no scope", verified(t), []string{"editor"}, seal.ErrForbidden},
		{"an anonymous caller", t.Context(), nil, seal.ErrUnauthenticated},
		{"an anonymous caller asked a role", t.Context(), []string{"role:editor"}, seal.ErrUnauthenticated},
	} {
		if err := ward.Authorize(test.ctx, test.scopes...); !errors.Is(err, test.want) {
			t.Errorf("%s: %v, want %v", test.name, err, test.want)
		}
	}
}
