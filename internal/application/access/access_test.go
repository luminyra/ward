package access_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/application/access"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/org"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
	"github.com/luminyra/writ"
)

var now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// world is an app, its users and organizations, and the transactions
// around them.
type world struct {
	org.Repository
	app    *app.App
	users  map[uuid.UUID]*user.User
	orgs   map[uuid.UUID]*org.Organization
	roles  map[uuid.UUID][]string
	txs    int
	inTx   bool
	writes []string
}

func newWorld(t *testing.T) *world {
	t.Helper()
	a, err := app.New(uuid.NewV7(), "Shop", now)
	if err != nil {
		t.Fatal(err)
	}
	return &world{app: a, users: map[uuid.UUID]*user.User{}, orgs: map[uuid.UUID]*org.Organization{}, roles: map[uuid.UUID][]string{}}
}

func (w *world) Tx(ctx context.Context, fn func(context.Context) error) error {
	w.txs++
	w.inTx = true
	defer func() { w.inTx = false }()
	return fn(ctx)
}

func (w *world) write(what string) {
	if !w.inTx {
		what += " outside a transaction"
	}
	w.writes = append(w.writes, what)
}

type apps struct{ *world }

func (a apps) Get(_ context.Context, id uuid.UUID) (*app.App, error) {
	if id != a.app.ID() {
		return nil, app.ErrNotFound
	}
	return a.app, nil
}

type users struct{ *world }

func (u users) Get(_ context.Context, id uuid.UUID) (*user.User, error) {
	if found, ok := u.users[id]; ok {
		return found, nil
	}
	return nil, user.ErrNotFound
}

func (w *world) Add(_ context.Context, o *org.Organization) error {
	w.write("add")
	w.orgs[o.ID()] = o
	return nil
}

func (w *world) Get(_ context.Context, id uuid.UUID) (*org.Organization, error) {
	if o, ok := w.orgs[id]; ok {
		return o, nil
	}
	return nil, org.ErrNotFound
}

func (w *world) Rename(context.Context, *org.Organization) error { w.write("rename"); return nil }
func (w *world) Delete(_ context.Context, id uuid.UUID) error {
	w.write("delete")
	delete(w.orgs, id)
	return nil
}

func (w *world) SetMember(_ context.Context, _ uuid.UUID, m org.Member) (org.Member, error) {
	w.write("member")
	return m, nil
}

func (w *world) RemoveMember(context.Context, uuid.UUID, uuid.UUID) error {
	w.write("remove")
	return org.ErrNotMember
}

func (w *world) SetAppRoles(_ context.Context, _, userID uuid.UUID, roles []string) error {
	w.write("roles")
	w.roles[userID] = roles
	return nil
}

func (w *world) service(layers ...writ.Layer) *access.Service {
	return &access.Service{Apps: apps{w}, Users: users{w}, Orgs: w, Clock: clock.Fixed(now), Tx: w, Layers: layers}
}

func TestEveryChangeIsACommandInOneTransaction(t *testing.T) {
	w := newWorld(t)
	var ops []string
	trace := writ.Middleware(func(ctx context.Context, call writ.Call, next func(context.Context) error) error {
		ops = append(ops, call.Operation)
		return next(ctx)
	})
	s := w.service(trace)
	ctx := t.Context()
	ada, err := user.Register(uuid.NewV7(), w.app.PoolID(), user.RestoreEmail("ada@example.test").Identifier(), "Ada", "hash", now)
	if err != nil {
		t.Fatal(err)
	}
	w.users[ada.ID()] = ada

	o, err := s.Create(ctx, w.app.ID(), "Acme")
	if err != nil {
		t.Fatal(err)
	}
	if renamed, err := s.Rename(ctx, w.app.ID(), o.ID(), "Acme Inc"); err != nil || renamed.Name() != "Acme Inc" {
		t.Fatalf("rename: %v", err)
	}
	if m, err := s.SetMember(ctx, w.app.ID(), o.ID(), ada.ID(), []string{"admin"}); err != nil || !slices.Equal(m.Roles, []string{"admin"}) {
		t.Fatalf("member: %+v %v", m, err)
	}
	if err := s.RemoveMember(ctx, w.app.ID(), o.ID(), ada.ID()); !errors.Is(err, org.ErrNotMember) {
		t.Fatalf("remove: %v", err)
	}
	if roles, err := s.SetRoles(ctx, w.app.ID(), ada.ID(), []string{"editor"}); err != nil || !slices.Equal(roles, []string{"editor"}) {
		t.Fatalf("roles: %v %v", roles, err)
	}
	if err := s.Delete(ctx, w.app.ID(), o.ID()); err != nil {
		t.Fatal(err)
	}
	if want := []string{"add", "rename", "member", "remove", "roles", "delete"}; !slices.Equal(w.writes, want) || w.txs != 6 {
		t.Fatalf("writes %v in %d transactions", w.writes, w.txs)
	}
	want := []string{"access.CreateOrganization", "access.RenameOrganization", "access.SetMember", "access.RemoveMember",
		"access.SetRoles", "access.DeleteOrganization"}
	if !slices.Equal(ops, want) {
		t.Fatalf("operations %v", ops)
	}
}

func TestInvalidRolesOpenNoTransaction(t *testing.T) {
	w := newWorld(t)
	s := w.service()
	ctx := t.Context()
	bad := []string{"Not A Role!"}
	if _, err := s.SetRoles(ctx, uuid.NewV7(), uuid.NewV7(), bad); err == nil || errors.Is(err, app.ErrNotFound) {
		t.Fatalf("roles: %v", err)
	}
	if _, err := s.SetMember(ctx, uuid.NewV7(), uuid.NewV7(), uuid.NewV7(), bad); err == nil || errors.Is(err, app.ErrNotFound) {
		t.Fatalf("member: %v", err)
	}
	if w.txs != 0 {
		t.Fatalf("%d transactions", w.txs)
	}
	// The pool bounds what a command reaches.
	other := uuid.NewV7()
	if _, err := s.SetRoles(ctx, w.app.ID(), other, []string{"editor"}); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("a stranger: %v", err)
	}
	if _, err := s.Create(ctx, other, "Acme"); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("unknown app: %v", err)
	}
	if err := s.Delete(ctx, w.app.ID(), other); !errors.Is(err, org.ErrNotFound) {
		t.Fatalf("unknown organization: %v", err)
	}
	if len(w.writes) != 0 {
		t.Fatalf("writes %v", w.writes)
	}
}

type appRoles func(appID, userID uuid.UUID) ([]string, error)

func (f appRoles) AppRoles(_ context.Context, appID, userID uuid.UUID) ([]string, error) {
	return f(appID, userID)
}

func TestAdmins(t *testing.T) {
	console, root := uuid.NewV7(), uuid.NewV7()
	broken := errors.New("broken")
	admins := func(roles []string, err error) access.Admins {
		return access.Admins{AppID: console, Holding: []string{"ward.admin", "ward.support"}, Roles: appRoles(func(appID, userID uuid.UUID) ([]string, error) {
			if appID != console || userID != root {
				t.Errorf("asked for the roles of %v in %v", userID, appID)
			}
			return roles, err
		})}
	}
	who := session.Identity{AppID: console, UserID: root}
	for name, tc := range map[string]struct {
		admins access.Admins
		who    session.Identity
		want   bool
	}{
		"one of the roles": {admins([]string{"editor", "ward.support"}, nil), who, true},
		"other roles":      {admins([]string{"editor"}, nil), who, false},
		"no roles":         {admins(nil, nil), who, false},
		"another app":      {admins([]string{"ward.admin"}, nil), session.Identity{AppID: uuid.NewV7(), UserID: root}, false},
	} {
		if got, err := tc.admins.IsAdmin(t.Context(), tc.who); got != tc.want || err != nil {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
	if _, err := admins(nil, broken).IsAdmin(t.Context(), who); !errors.Is(err, broken) {
		t.Errorf("got %v", err)
	}
}
