//go:build integration

package persistence_test

import (
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestIdentifiersAreUniquePerPool(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	repo := persistence.NewUserRepository(db)
	shop, blog := newApp(t, db), newApp(t, db)
	name := func(s string) user.Identifier {
		id, err := user.ParseUsername(s)
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	phone := user.RestoreIdentifier(user.PhoneKind, "+8613800138000")
	add := func(poolID uuid.UUID, ids ...user.Identifier) (*user.User, error) {
		var claims []user.Claim
		for _, id := range ids {
			claims = append(claims, user.Claim{Identifier: id})
		}
		u, err := user.Import(uuid.NewV7(), poolID, claims, "", "hash", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return u, repo.Add(ctx, u)
	}

	ada, err := add(shop.PoolID(), name("Ada"), phone)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := add(shop.PoolID(), name("ADA")); !errors.Is(err, user.ErrUsernameTaken) {
		t.Fatalf("got %v, want ErrUsernameTaken", err)
	}
	if _, err := add(shop.PoolID(), name("grace"), phone); !errors.Is(err, user.ErrPhoneTaken) {
		t.Fatalf("got %v, want ErrPhoneTaken", err)
	}
	if _, err := add(blog.PoolID(), name("Ada"), phone); err != nil {
		t.Fatalf("another pool: %v", err)
	}
	// A refused user leaves nothing behind.
	grace, err := add(shop.PoolID(), name("grace"))
	if err != nil {
		t.Fatal(err)
	}

	for _, id := range []user.Identifier{name("ada"), phone} {
		if found, err := repo.Find(ctx, shop.PoolID(), id); err != nil || found.ID() != ada.ID() {
			t.Fatalf("Find(%s): %v", id, err)
		}
	}
	if err := repo.Update(ctx, grace.ID(), func(u *user.User) error { return u.SetUsername(name("ada"), user.UsernamePolicy{}, time.Now()) }); !errors.Is(err, user.ErrUsernameTaken) {
		t.Fatalf("got %v, want ErrUsernameTaken", err)
	}
	// A name given up is free to take.
	if err := repo.Update(ctx, ada.ID(), func(u *user.User) error { return u.SetUsername(name("countess"), user.UsernamePolicy{}, time.Now()) }); err != nil {
		t.Fatal(err)
	}
	if err := repo.Update(ctx, grace.ID(), func(u *user.User) error { return u.SetUsername(name("ada"), user.UsernamePolicy{}, time.Now()) }); err != nil {
		t.Fatal(err)
	}
	listed, err := repo.List(ctx, shop.PoolID(), user.Page{Limit: 10})
	if err != nil || len(listed) != 2 || listed[0].Username() != "countess" || listed[0].Phone() != phone.String() || listed[1].Username() != "ada" {
		t.Fatalf("List: %v", err)
	}
}

func TestAppsShareAPool(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	apps, users, sessions := persistence.NewAppRepository(db), persistence.NewUserRepository(db), persistence.NewSessionRepository(db)
	shop := newApp(t, db)
	blog, err := app.New(uuid.NewV7(), "Blog", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	blog.JoinPool(shop.PoolID())
	if err := apps.Add(ctx, blog); err != nil {
		t.Fatal(err)
	}
	if err := apps.Update(ctx, blog.ID(), func(a *app.App) error {
		return a.SetSignUp([]user.Kind{user.UsernameKind, user.EmailKind})
	}); err != nil {
		t.Fatal(err)
	}
	got, err := apps.Get(ctx, blog.ID())
	if err != nil || got.PoolID() != shop.PoolID() || !slices.Equal(got.SignUp(), []user.Kind{user.UsernameKind, user.EmailKind}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	ids, err := apps.AppsOfPool(ctx, shop.PoolID())
	if err != nil || !slices.Equal(ids, []uuid.UUID{shop.ID(), blog.ID()}) {
		t.Fatalf("AppsOfPool: %v, %v", ids, err)
	}

	ada := newUser(t, db, shop.PoolID(), "ada@example.test")
	policy := session.Policy{Idle: time.Hour, Lifetime: time.Hour}
	for _, a := range []uuid.UUID{shop.ID(), blog.ID()} {
		started, _ := session.Start(uuid.NewV7(), a, ada.ID(), time.Now(), policy)
		if err := sessions.Add(ctx, started); err != nil {
			t.Fatal(err)
		}
	}

	// Deleting one of the apps leaves the accounts to the other, without the
	// sessions of the deleted one.
	confirm := func(*app.App) error { return nil }
	if err := apps.Delete(ctx, shop.ID(), confirm); err != nil {
		t.Fatal(err)
	}
	if _, err := users.Get(ctx, ada.ID()); err != nil {
		t.Fatalf("the account went with an app that shared it: %v", err)
	}
	open, err := sessions.OpenOfUser(ctx, ada.ID(), time.Now())
	if err != nil || len(open) != 1 || open[0].AppID() != blog.ID() {
		t.Fatalf("sessions: %v, %v", open, err)
	}
	// The pool cannot be entered once its last app is gone.
	late, err := app.New(uuid.NewV7(), "Late", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	late.JoinPool(shop.PoolID())
	// The last one takes them with it.
	if err := apps.Delete(ctx, blog.ID(), confirm); err != nil {
		t.Fatal(err)
	}
	if _, err := users.Get(ctx, ada.ID()); !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
	if err := apps.Add(ctx, late); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}
