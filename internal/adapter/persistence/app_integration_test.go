//go:build integration

package persistence_test

import (
	"context"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

func newApp(t *testing.T, db *cask.DB, origins ...string) *app.App {
	t.Helper()
	a, err := app.New(uuid.NewV7(), "Shop", time.Now().UTC().Truncate(time.Microsecond))
	if err == nil {
		err = a.SetAllowedOrigins(origins)
	}
	if err == nil {
		err = persistence.NewAppRepository(db).Add(t.Context(), a)
	}
	if err != nil {
		t.Fatal(err)
	}
	return a
}

func TestAppRepository(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	repo := persistence.NewAppRepository(db)
	ctx := t.Context()
	shop := newApp(t, db, "https://shop.example.com", "https://admin.shop.example.com")

	got, err := repo.Get(ctx, shop.ID())
	if err != nil || got.ID() != shop.ID() || got.Name() != "Shop" || !got.CreatedAt().Equal(shop.CreatedAt()) ||
		!slices.Equal(got.AllowedOrigins(), []app.Origin{"https://admin.shop.example.com", "https://shop.example.com"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if _, err := repo.Get(ctx, uuid.NewV7()); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
	if err := repo.Add(ctx, shop); err == nil {
		t.Fatal("a duplicate app was stored")
	}

	if err := repo.Update(ctx, shop.ID(), func(a *app.App) error {
		return a.SetAllowedOrigins([]string{"https://blog.example.com"})
	}); err != nil {
		t.Fatal(err)
	}
	failure := errors.New("rejected")
	if err := repo.Update(ctx, shop.ID(), func(a *app.App) error {
		_ = a.SetAllowedOrigins(nil)
		return failure
	}); !errors.Is(err, failure) {
		t.Fatal("an update's failure was lost")
	}
	if got, _ := repo.Get(ctx, shop.ID()); !slices.Equal(got.AllowedOrigins(), []app.Origin{"https://blog.example.com"}) {
		t.Fatalf("a failed update changed the origins: %v", got.AllowedOrigins())
	}
	if err := repo.Update(ctx, uuid.NewV7(), func(*app.App) error { return nil }); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}

	// The login policy is kept, and starts empty.
	if p := got.LoginPolicy(); len(p.Rules) != 0 || p.MaxSessions != 0 {
		t.Fatalf("a new app has the policy %+v", p)
	}
	policy := session.LoginPolicy{MaxSessions: 4, Rules: []session.PlatformRule{
		{Platform: session.Windows, Conflict: session.Reject}, {Platform: session.IOS, Conflict: session.Replace},
	}}
	if err := repo.Update(ctx, shop.ID(), func(a *app.App) error { return a.SetLoginPolicy(policy) }); err != nil {
		t.Fatal(err)
	}
	got, err = repo.Get(ctx, shop.ID())
	if err != nil || got.LoginPolicy().MaxSessions != 4 || !slices.Equal(got.LoginPolicy().Rules, policy.Normalized().Rules) {
		t.Fatalf("got %+v, %v", got.LoginPolicy(), err)
	}
	all, err := persistence.NewAppReadModel(db).AllApps(ctx)
	if err != nil || len(all) != 1 || all[0].LoginPolicy().MaxSessions != 4 {
		t.Fatalf("all apps: %v", err)
	}
	// As are the passkeys' settings.
	if p := got.Passkeys(); p.RPID != "" || len(p.Origins) != 0 {
		t.Fatalf("a new app takes passkeys: %+v", p)
	}
	origins := []string{"https://a.example.com", "https://b.example.com"}
	if err := repo.Update(ctx, shop.ID(), func(a *app.App) error { return a.SetPasskeys("example.com", origins) }); err != nil {
		t.Fatal(err)
	}
	all, err = persistence.NewAppReadModel(db).AllApps(ctx)
	if err != nil || all[0].Passkeys().RPID != "example.com" || !slices.Equal(all[0].Passkeys().Origins, origins) {
		t.Fatalf("got %+v, %v", all[0].Passkeys(), err)
	}
	if err := repo.Update(ctx, shop.ID(), func(a *app.App) error { return a.SetPasskeys("example.com", nil) }); err != nil {
		t.Fatal(err)
	}
	if got, err = repo.Get(ctx, shop.ID()); err != nil || got.Passkeys().RPID != "example.com" || len(got.Passkeys().Origins) != 0 {
		t.Fatalf("got %+v, %v", got.Passkeys(), err)
	}
	if _, err := db.Exec(ctx, `UPDATE apps SET platform_rules = '{"ios": "kick"}'`); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Get(ctx, shop.ID()); err == nil {
		t.Fatal("a garbled policy was read")
	}
	if _, err := persistence.NewAppReadModel(db).AllApps(ctx); err == nil {
		t.Fatal("a garbled policy was listed")
	}
	if _, err := db.Exec(ctx, `UPDATE apps SET platform_rules = '[]'`); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Get(ctx, shop.ID()); err == nil {
		t.Fatal("a policy that is not an object was read")
	}
}

func TestAppReadModel(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	rm := persistence.NewAppReadModel(db)
	ctx := t.Context()
	shop := newApp(t, db, "https://shop.example.com")
	blog := newApp(t, db)

	if got, err := rm.AppByID(ctx, shop.ID()); err != nil || got.ID() != shop.ID() {
		t.Fatalf("got %v, %v", got, err)
	}
	all, err := rm.AllApps(ctx)
	if err != nil || len(all) != 2 || all[0].ID() != shop.ID() || len(all[0].AllowedOrigins()) != 1 || len(all[1].AllowedOrigins()) != 0 {
		t.Fatalf("got %v, %v", all, err)
	}

	for _, tc := range []struct {
		id     uuid.UUID
		origin app.Origin
		want   bool
	}{
		{uuid.UUID{}, "https://shop.example.com", true},
		{uuid.UUID{}, "https://evil.example.com", false},
		{shop.ID(), "https://shop.example.com", true},
		{blog.ID(), "https://shop.example.com", false},
		{uuid.NewV7(), "https://shop.example.com", false},
	} {
		if got, err := rm.OriginAllowed(ctx, tc.id, tc.origin); err != nil || got != tc.want {
			t.Errorf("OriginAllowed(%v, %q) = %v, %v", tc.id, tc.origin, got, err)
		}
	}
}

func TestReadsFailWithTheDatabase(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	rm := persistence.NewAppReadModel(db)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := rm.AllApps(ctx); err == nil {
		t.Fatal("AllApps ignored a canceled context")
	}
	if _, err := rm.AppByID(ctx, uuid.NewV7()); err == nil || errors.Is(err, app.ErrNotFound) {
		t.Fatal("a database failure looked like a missing app")
	}
	if _, err := rm.SecretKeysOfApp(ctx, uuid.NewV7()); err == nil {
		t.Fatal("SecretKeysOfApp ignored a canceled context")
	}
	if err := persistence.NewAppRepository(db).Update(ctx, uuid.NewV7(), func(*app.App) error { return nil }); err == nil || errors.Is(err, app.ErrNotFound) {
		t.Fatal("a database failure looked like a missing app")
	}
	if err := persistence.NewSecretKeyRepository(db).Update(ctx, uuid.NewV7(), uuid.NewV7(), func(*app.SecretKey) error { return nil }); err == nil || errors.Is(err, app.ErrSecretKeyNotFound) {
		t.Fatal("a database failure looked like a missing key")
	}
	users := persistence.NewUserRepository(db)
	email, _ := user.ParseEmail("ada@example.test")
	tokens := persistence.NewLinkTokenRepository(db)
	sessions := persistence.NewSessionRepository(db)
	pushes := persistence.NewPushRepository(db)
	for name, err := range map[string]error{
		"user get":        second(users.Get(ctx, uuid.NewV7())),
		"user find":       second(users.Find(ctx, uuid.NewV7(), email.Identifier())),
		"user update":     users.Update(ctx, uuid.NewV7(), func(*user.User) error { return nil }),
		"token take":      second(tokens.Take(ctx, seal.HashOpaqueToken("x"), user.VerifyEmail)),
		"token find":      second(tokens.Find(ctx, seal.HashOpaqueToken("x"), user.VerifyEmail)),
		"token cleanup":   second(tokens.DeleteExpired(ctx, time.Now())),
		"session update":  sessions.UpdateByToken(ctx, seal.HashOpaqueToken("x"), func(context.Context, *session.Session, session.Presented) error { return nil }),
		"session end":     second(sessions.EndAllOfUser(ctx, uuid.NewV7(), uuid.UUID{}, time.Now(), session.Revoked)),
		"session end one": second(sessions.End(ctx, uuid.NewV7(), uuid.NewV7(), time.Now(), session.Revoked)),
		"session lock":    sessions.Update(ctx, uuid.NewV7(), func(context.Context, *session.Session) error { return nil }),
		"session expiry":  second(sessions.EndExpired(ctx, time.Now(), 1)),
		"push put":        second(pushes.Put(ctx, uuid.NewV7(), session.PushRegistration{})),
		"push drop":       second(pushes.Drop(ctx, uuid.NewV7(), session.FCM, "t", time.Now())),
		"push list":       second(pushes.OfUser(ctx, uuid.NewV7(), time.Now())),
		"push remove":     second(pushes.Remove(ctx, uuid.NewV7(), "", time.Now())),
		"session delete":  second(sessions.EndAllOfDeleted(ctx, uuid.NewV7(), time.Now())),
		"session get":     second(sessions.Get(ctx, uuid.NewV7())),
		"sessions open":   second(sessions.OpenOfUser(ctx, uuid.NewV7(), time.Now())),
		"user list":       second(users.List(ctx, uuid.NewV7(), user.Page{Limit: 1})),
		"user delete":     users.Delete(ctx, uuid.NewV7()),
		"tokens delete":   tokens.DeleteAllOfUser(ctx, uuid.NewV7()),
		"app delete":      persistence.NewAppRepository(db).Delete(ctx, uuid.NewV7(), func(*app.App) error { return nil }),
		"session cleanup": second(sessions.DeleteExpired(ctx, time.Now())),
	} {
		if err == nil || errors.Is(err, user.ErrNotFound) || errors.Is(err, user.ErrInvalidLinkToken) || errors.Is(err, session.ErrInvalidToken) {
			t.Errorf("%s: a database failure was hidden or misread: %v", name, err)
		}
	}
}

func second[T any](_ T, err error) error { return err }

func TestEmailLinksAndPicturesPersist(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	a := newApp(t, db)
	repo := persistence.NewAppRepository(db)
	if err := repo.Update(t.Context(), a.ID(), func(a *app.App) error {
		return errors.Join(a.SetPictureURL("https://cdn.example.com/{key}"),
			a.SetProvider(app.Provider{ID: "google", Name: "Google", Issuer: "https://accounts.google.com", ClientID: "c", ClientSecret: "s", TakePicture: true}),
			a.SetEmailLinks("https://shop.example.com/verify", "https://shop.example.com/reset", "https://shop.example.com/email"))
	}); err != nil {
		t.Fatal(err)
	}
	want := app.EmailLinks{
		VerifyEmail: "https://shop.example.com/verify", ResetPassword: "https://shop.example.com/reset",
		ChangeEmail: "https://shop.example.com/email",
	}
	got, err := persistence.NewAppReadModel(db).AppByID(t.Context(), a.ID())
	if err != nil || got.EmailLinks() != want {
		t.Fatalf("got %+v, %v", got.EmailLinks(), err)
	}
	if p, _ := got.Provider("google"); got.PictureURL() != "https://cdn.example.com/{key}" || !p.TakePicture {
		t.Fatalf("pictures at %q, taken %t", got.PictureURL(), p.TakePicture)
	}
}

func TestAPoolHasOneAdmissionPolicy(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	repo, reads := persistence.NewAppRepository(db), persistence.NewAppReadModel(db)
	join := func(pool *app.App) *app.App {
		t.Helper()
		a, err := app.New(uuid.NewV7(), "Blog", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		a.JoinPool(pool.PoolID())
		if err := repo.Add(ctx, a); err != nil {
			t.Fatal(err)
		}
		return a
	}
	set := func(a *app.App, policy string) error {
		return repo.Update(ctx, a.ID(), func(a *app.App) error { return a.SetAdmission(policy) })
	}
	// want checks every way to read the policy.
	want := func(policy string, of ...*app.App) {
		t.Helper()
		all, err := reads.AllApps(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range of {
			one, err := repo.Get(ctx, a.ID())
			if err != nil || one.Admission() != policy {
				t.Fatalf("%s: %v, %v, want %s", a.ID(), one.Admission(), err, policy)
			}
			if i := slices.IndexFunc(all, func(o *app.App) bool { return o.ID() == a.ID() }); all[i].Admission() != policy {
				t.Fatalf("%s is listed as %s, want %s", a.ID(), all[i].Admission(), policy)
			}
		}
	}
	shop, alone := newApp(t, db), newApp(t, db)
	if err := set(shop, app.InviteOnly); err != nil {
		t.Fatal(err)
	}
	blog := join(shop)
	want(app.InviteOnly, shop, blog)
	if blog.Admission() != app.InviteOnly {
		t.Fatal("the app that was added does not know its policy")
	}
	if err := set(blog, app.Open); err != nil {
		t.Fatal(err)
	}
	want(app.Open, shop, blog, alone)

	// Whatever joins or changes at once, the pool ends with one policy.
	var group sync.WaitGroup
	joined := make(chan *app.App, 5)
	for i := range 10 {
		group.Go(func() {
			if i%2 == 0 {
				joined <- join(shop)
			} else if err := set([]*app.App{shop, blog}[i/2%2], []string{app.Open, app.InviteOnly, app.Closed}[i%3]); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	var policies int
	if err := db.Pool().QueryRowContext(ctx, `SELECT count(DISTINCT admission) FROM apps WHERE pool_id = $1`, shop.PoolID()).Scan(&policies); err != nil || policies != 1 {
		t.Fatalf("%d policies in a pool, %v", policies, err)
	}

	// A change of something else leaves the policy alone.
	if err := set(shop, app.Closed); err != nil {
		t.Fatal(err)
	}
	if err := repo.Update(ctx, blog.ID(), func(a *app.App) error { return a.Rename("Journal") }); err != nil {
		t.Fatal(err)
	}
	want(app.Closed, shop, blog)
	want(app.Open, alone)
}
