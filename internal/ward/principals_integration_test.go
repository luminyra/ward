//go:build integration

package ward

import (
	"context"
	"errors"
	"net/http/httptest"
	"slices"
	"testing"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/authz"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/machine"
)

// Principals reads machines and people as they are now, and tells a caller
// only of those it may know of.
func TestPrincipals(t *testing.T) {
	ctx := t.Context()
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS).Pool()
	exec := func(query string, args ...any) {
		t.Helper()
		if _, err := db.ExecContext(ctx, query, args...); err != nil {
			t.Fatal(err)
		}
	}
	id := func() string { return uuid.NewV7().String() }
	app, otherApp, org, otherOrg := id(), id(), id(), id()
	pool := app
	alice, bob, mallory, robot := id(), id(), id(), id()
	exec("INSERT INTO pools VALUES ($1)", app)
	exec("INSERT INTO apps(id,name,created_at,pool_id) VALUES ($1,'test',now(),$1),($2,'other',now(),$1)", app, otherApp)
	exec("INSERT INTO organizations VALUES ($1,$2,'one',now()),($3,$2,'two',now())", org, app, otherOrg)
	for _, u := range []string{alice, bob, mallory, robot} {
		exec("INSERT INTO users(id,pool_id,display_name,password_hash,status,created_at,updated_at,version) VALUES ($1,$2,'person','x','active',now(),now(),1)", u, app)
	}
	exec("INSERT INTO organization_members VALUES ($1,$2,'credential_admin',now()),($1,$3,'viewer',now()),($1,$4,'credential_admin sandbox_builder',now()),($5,$6,'credential_admin',now())",
		org, alice, bob, robot, otherOrg, mallory)
	exec("INSERT INTO app_roles VALUES ($1,$2,'agent sandbox_builder')", app, robot)
	made := func(app, owner, org, roles, orgRoles string) string {
		m := id()
		exec(`INSERT INTO machines(id,app_id,pool_id,kind,display_name,owner_id,organization_id,roles,organization_roles,created_at,updated_at)
 VALUES ($1,$2,$3,'agent','helper',NULLIF($4,'')::uuid,NULLIF($5,'')::uuid,$6,$7,now(),now())`, m, app, pool, owner, org, roles, orgRoles)
		exec("INSERT INTO machine_keys(machine_id,id,public_key,name,created_at) VALUES ($1,'k1','x','',now())", m)
		return m
	}
	// Roles that would make a person a manager do nothing for a machine.
	inOrg := made(app, alice, org, "credential_admin sandbox_builder", "credential_admin sandbox_builder")
	personal := made(app, alice, "", "", "")
	sibling := made(app, alice, "", "", "")
	strangers := made(app, bob, "", "", "")
	unowned := made(app, "", "", "", "")
	elsewhere := made(app, "", otherOrg, "", "")
	foreign := made(otherApp, alice, "", "", "")
	// apart is an app with users of its own; the other two share theirs.
	apart, eve, theirs := id(), id(), id()
	exec("INSERT INTO pools VALUES ($1)", apart)
	exec("INSERT INTO apps(id,name,created_at,pool_id) VALUES ($1,'apart',now(),$1)", apart)
	exec("INSERT INTO organizations VALUES ($1,$2,'theirs',now())", theirs, apart)
	exec("INSERT INTO users(id,pool_id,display_name,password_hash,status,created_at,updated_at,version) VALUES ($1,$2,'person','x','active',now(),now(),1)", eve, apart)
	exec("INSERT INTO organization_members VALUES ($1,$2,'credential_admin',now())", theirs, eve)
	m := func(id string) string {
		u, _ := uuid.Parse(id)
		return machine.FormatID(u)
	}
	actors := map[string]authz.Actor{
		"alice":     {App: app, User: alice, Org: org},
		"alone":     {App: app, User: alice},
		"robot":     {App: app, User: robot, Org: org},
		"inOrg":     {Kind: authz.KindMachine, App: app, User: m(inOrg), Org: org, Key: "k1"},
		"personal":  {Kind: authz.KindMachine, App: app, User: m(personal), Key: "k1"},
		"unowned":   {Kind: authz.KindMachine, App: app, User: m(unowned), Key: "k1"},
		"oldKey":    {Kind: authz.KindMachine, App: app, User: m(personal), Key: "k0"},
		"noKey":     {Kind: authz.KindMachine, App: app, User: m(personal)},
		"oldOrg":    {Kind: authz.KindMachine, App: app, User: m(inOrg), Org: otherOrg, Key: "k1"},
		"wrongApp":  {Kind: authz.KindMachine, App: otherApp, User: m(personal), Key: "k1"},
		"sharedApp": {App: otherApp, User: alice},
		"eve":       {App: apart, User: eve, Org: theirs},
		"eveAlone":  {App: apart, User: eve},
		// A person of one app in another, and in an organization that is not
		// theirs or not of their app.
		"wrongPool":  {App: apart, User: alice},
		"wrongOrg":   {App: app, User: alice, Org: otherOrg},
		"foreignOrg": {App: apart, User: eve, Org: org},
		"noOne":      {App: app, User: id()},
		"imaginary":  {Kind: authz.KindMachine, App: app, User: m(id()), Key: "k1"},
	}
	h := authz.NewHandler(db, func(_ context.Context, token string) (authz.Actor, error) {
		if a, ok := actors[token]; ok {
			return a, nil
		}
		return authz.Actor{}, authz.ErrDenied
	}, nil)
	srv := httptest.NewServer(h)
	defer srv.Close()
	c, err := authz.NewClient(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	ask := func(token string, ids ...string) authz.Principals {
		t.Helper()
		p, err := c.Principals(ctx, token, ids...)
		if err != nil {
			t.Fatalf("%s: %v", token, err)
		}
		return p
	}
	denied := func(token string) {
		t.Helper()
		if _, err := c.Principals(ctx, token); !errors.Is(err, authz.ErrDenied) {
			t.Fatalf("%s: %v", token, err)
		}
	}
	for _, token := range []string{"oldKey", "noKey", "oldOrg", "wrongApp", "imaginary", "nobody", "wrongPool", "wrongOrg", "foreignOrg", "noOne"} {
		denied(token)
	}

	all := []string{alice, bob, mallory, robot, m(inOrg), m(personal), m(sibling), m(strangers), m(unowned), m(elsewhere), m(foreign), eve, id()}
	for token, visible := range map[string][]string{
		"alice":    {alice, bob, robot, m(inOrg)},
		"inOrg":    {alice, bob, robot, m(inOrg)},
		"alone":    {alice, m(personal), m(sibling)},
		"personal": {alice, m(personal), m(sibling)},
		"unowned":  {m(unowned)},
		// Another app sees nothing of this one: neither its organizations nor
		// its machines, only the person that both apps sign in.
		"sharedApp": {alice, m(foreign)},
		"eve":       {eve},
		"eveAlone":  {eve},
	} {
		var got []string
		p := ask(token, all...)
		for _, id := range all {
			if _, ok := p.Principals[id]; ok {
				got = append(got, id)
			}
		}
		if !slices.Equal(got, visible) {
			t.Errorf("%s sees %v, want %v", token, got, visible)
		}
	}

	p := ask("inOrg", alice, bob, robot)
	if self := p.Caller; self.ID != m(inOrg) || self.Kind != authz.KindMachine || !self.Active || !self.Agent || self.Manager || !self.Builder ||
		self.Owner != alice || !self.OwnerActive || self.Org != org || self.Name != "helper" || self.MachineKind != "agent" {
		t.Fatalf("machine: %+v", self)
	}
	if a, b, r := p.Principals[alice], p.Principals[bob], p.Principals[robot]; !a.Manager || a.Agent || b.Manager || !b.Active || r.Manager || !r.Agent {
		t.Fatalf("people: %+v %+v %+v", a, b, r)
	}
	for _, bad := range [][]string{{"nope"}, {"machine_nope"}, {"machine_machine_" + inOrg}, make([]string, authz.MaxPrincipals+1)} {
		if _, err := c.Principals(ctx, "alice", bad...); !errors.Is(err, authz.ErrInvalid) {
			t.Errorf("%v: %v", bad, err)
		}
	}

	// Each change shows in the next answer.
	manager := func(want bool) {
		t.Helper()
		if p := ask("inOrg", alice).Principals[alice]; p.Manager != want {
			t.Fatalf("manager: %+v", p)
		}
	}
	exec("UPDATE organization_members SET roles='viewer' WHERE user_id=$1", alice)
	manager(false)
	exec("UPDATE organization_members SET roles='credential_admin' WHERE user_id=$1", alice)
	manager(true)
	exec("DELETE FROM organization_members WHERE user_id=$1", alice)
	if _, there := ask("inOrg", alice).Principals[alice]; there {
		t.Fatal("a former member is still known")
	}
	exec("UPDATE machines SET disabled=true WHERE id=$1", sibling)
	if p := ask("personal", m(sibling)).Principals[m(sibling)]; p.Active || p.Agent || !p.OwnerActive {
		t.Fatalf("disabled: %+v", p)
	}
	exec("UPDATE machines SET disabled=true WHERE id=$1", inOrg)
	denied("inOrg")
	exec("UPDATE machines SET disabled=false WHERE id=$1", inOrg)
	ask("inOrg")
	exec("UPDATE machine_keys SET expires_at=now() WHERE machine_id=$1", inOrg)
	denied("inOrg")
	exec("UPDATE machine_keys SET expires_at=NULL WHERE machine_id=$1", inOrg)
	ask("inOrg")
	exec("UPDATE machines SET organization_id=$2 WHERE id=$1", inOrg, otherOrg)
	denied("inOrg")
	exec("UPDATE users SET status='disabled' WHERE id=$1", alice)
	denied("personal")
	denied("alone")
	exec("UPDATE users SET status='active' WHERE id=$1", alice)
	ask("personal")
	exec("DELETE FROM machine_keys WHERE machine_id=$1", personal)
	denied("personal")
	srv.Close()
	if _, err := c.Principals(ctx, "alice"); !errors.Is(err, authz.ErrUnavailable) {
		t.Fatal(err)
	}
}
