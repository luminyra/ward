//go:build integration

package authz_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/authz"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
)

func TestDelegation(t *testing.T) {
	ctx := t.Context()
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS).Pool()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	id := func() string { return uuid.NewV7().String() }
	app, org, user, agent, credential := id(), id(), id(), id(), id()
	exec("INSERT INTO pools VALUES ($1)", app)
	exec("INSERT INTO apps(id,name,created_at,pool_id) VALUES ($1,'test',now(),$1)", app)
	exec("INSERT INTO organizations VALUES ($1,$2,'demo',now())", org, app)
	for _, u := range []string{user, agent} {
		exec("INSERT INTO users(id,pool_id,display_name,password_hash,status,created_at,updated_at,version) VALUES ($1,$2,'demo','x','active',now(),now(),1)", u, app)
		exec("INSERT INTO organization_members VALUES ($1,$2,'credential_admin sandbox_builder',now())", org, u)
	}
	exec("INSERT INTO app_roles VALUES ($1,$2,'agent sandbox_builder')", app, agent)
	owner := authz.Actor{User: user, App: app, Org: org, Session: id()}
	worker := authz.Actor{User: agent, App: app, Org: org, Session: id()}
	authenticate := func(_ context.Context, token string) (authz.Actor, error) {
		switch token {
		case "alice":
			return owner, nil
		case "agent":
			return worker, nil
		default:
			return authz.Actor{}, authz.ErrDenied
		}
	}
	coffer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer alice" || r.URL.Path != "/v1/credentials/"+credential {
			w.WriteHeader(403)
			return
		}
		fmt.Fprintf(w, `{"id":%q,"active":true}`, credential)
	}))
	defer coffer.Close()
	h, err := authz.Handler(db, authenticate, coffer.URL)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c, err := authz.NewClient(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	if a, err := c.Current(ctx, "agent"); err != nil || a.Manager || !a.Agent || !a.Builder {
		t.Fatal(a, err)
	}
	scope := authz.Scope{Target: "coffer", Resource: credential, Action: authz.Issues, Repository: "123"}
	r := authz.Request{Subject: agent, Scope: scope, Expires: time.Now().Add(time.Hour)}
	for _, token := range []string{"agent", "imposter"} {
		if _, err := c.Create(ctx, token, r); !errors.Is(err, authz.ErrDenied) {
			t.Fatal(err)
		}
	}
	for _, bad := range []string{"0", "0003", "-1", "1/2"} {
		invalid := r
		invalid.Repository = bad
		if _, err := c.Create(ctx, "alice", invalid); !errors.Is(err, authz.ErrInvalid) {
			t.Fatal(err)
		}
	}
	expired := r
	expired.Expires = time.Now().Add(-time.Hour)
	if _, err := c.Create(ctx, "alice", expired); !errors.Is(err, authz.ErrInvalid) {
		t.Fatal(err)
	}
	forever := r
	forever.Expires = time.Now().Add(authz.MaxLifetime + time.Hour)
	if _, err := c.Create(ctx, "alice", forever); !errors.Is(err, authz.ErrInvalid) {
		t.Fatal(err)
	}
	self := r
	self.Subject = user
	if _, err := c.Create(ctx, "alice", self); !errors.Is(err, authz.ErrDenied) {
		t.Fatal(err)
	}
	other := r
	other.Resource = id()
	if _, err := c.Create(ctx, "alice", other); !errors.Is(err, authz.ErrDenied) {
		t.Fatal(err)
	}
	g, err := c.Create(ctx, "alice", r)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := c.Get(ctx, "alice", g.ID); err != nil || got.Version != 1 || got.Grantor != user {
		t.Fatal(got, err)
	}
	check := func(q authz.Check, effect string) {
		t.Helper()
		got, err := c.Check(ctx, "agent", q)
		if err != nil || got.Effect != effect || got.ID == "" {
			t.Fatal(got, err)
		}
	}
	if _, err := c.Get(ctx, "agent", g.ID); !errors.Is(err, authz.ErrDenied) {
		t.Fatal(err)
	}
	if _, err := c.Get(ctx, "alice", id()); !errors.Is(err, authz.ErrDenied) {
		t.Fatal(err)
	}
	check(authz.Check{GrantID: id(), Scope: scope}, authz.Deny)
	check(authz.Check{Scope: scope}, authz.Deny)
	q := authz.Check{GrantID: g.ID, Scope: scope}
	check(q, authz.Allow)
	check(authz.Check{Scope: authz.Scope{Target: "atoll", Resource: "build", Action: authz.CreateSandbox}}, authz.Allow)
	wrong := q
	wrong.Repository = "124"
	check(wrong, authz.Deny)
	exec("UPDATE organization_members SET roles='' WHERE user_id=$1", user)
	check(q, authz.Deny)
	exec("UPDATE organization_members SET roles='credential_admin' WHERE user_id=$1", user)
	for range 2 {
		revoked, err := c.Revoke(ctx, "alice", g.ID)
		if err != nil || revoked.Version != 2 || revoked.Revoked == nil {
			t.Fatal(revoked, err)
		}
	}
	check(q, authz.Deny)
	r.Approval = true
	g, err = c.Create(ctx, "alice", r)
	if err != nil {
		t.Fatal(err)
	}
	q.GrantID = g.ID
	check(q, authz.NeedsApproval)
	exec("UPDATE ward_delegations SET expires_at=now() WHERE id=$1", g.ID)
	check(q, authz.Deny)
	srv.Close()
	if _, err := c.Check(ctx, "agent", q); !errors.Is(err, authz.ErrUnavailable) {
		t.Fatal(err)
	}
}
