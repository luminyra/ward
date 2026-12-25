//go:build integration

package persistence_test

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
)

func TestIconRepository(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx, repo := t.Context(), persistence.NewIconRepository(db)
	shop, blog := newApp(t, db), newApp(t, db)
	icon := func(name string) app.Icon {
		return app.NewIcon(map[int][]byte{64: []byte(name + " 64"), 128: []byte(name + " 128"), 256: []byte(name + " 256")})
	}
	one, two := icon("one"), icon("two")
	// want checks which of the icons an app has.
	want := func(a *app.App, has, lacks app.Icon) {
		t.Helper()
		for _, size := range app.IconSizes {
			if got, err := repo.Image(ctx, a.ID(), has.Digest(), size); err != nil || string(got) != string(has.Image(size)) {
				t.Fatalf("size %d: %q, %v", size, got, err)
			}
			if _, err := repo.Image(ctx, a.ID(), lacks.Digest(), size); !errors.Is(err, app.ErrNoIcon) {
				t.Fatalf("the other icon: %v", err)
			}
		}
	}
	if err := errors.Join(repo.Put(ctx, shop.ID(), one), repo.Put(ctx, blog.ID(), one)); err != nil {
		t.Fatal(err)
	}
	want(shop, one, two)
	if err := repo.Put(ctx, shop.ID(), two); err != nil {
		t.Fatal(err)
	}
	want(shop, two, one)
	if err := errors.Join(repo.Delete(ctx, shop.ID()), repo.Delete(ctx, shop.ID())); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Image(ctx, shop.ID(), two.Digest(), 64); !errors.Is(err, app.ErrNoIcon) {
		t.Fatalf("deleted: %v", err)
	}
	want(blog, one, two)

	if err := persistence.NewAppRepository(db).Update(ctx, blog.ID(), func(a *app.App) error { a.SetIcon(one.Digest()); return nil }); err != nil {
		t.Fatal(err)
	}
	if got, err := persistence.NewAppReadModel(db).AppByID(ctx, blog.ID()); err != nil || got.Icon() != one.Digest() {
		t.Fatalf("the app: %v", err)
	}
}

func TestAppEventRepository(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx, repo := t.Context(), persistence.NewAppEventRepository(db)
	shop, by := newApp(t, db), uuid.NewV7()
	if _, err := db.Exec(ctx, `INSERT INTO users (id, pool_id, display_name, password_hash, status, created_at, updated_at, version)
		VALUES (@id, @pool, 'Ada', '', 'active', now(), now(), 1)`,
		cask.Args{"id": by, "pool": shop.PoolID()}); err != nil {
		t.Fatal(err)
	}
	at := time.Now().UTC().Truncate(time.Microsecond)
	from := activity.Client{IP: "203.0.113.7", UserAgent: "test"}
	all := []*app.Event{
		{ID: uuid.NewV7(), AppID: shop.ID(), Kind: app.IconSet, UserID: by, At: at.Add(-time.Hour), Client: from},
		{ID: uuid.NewV7(), AppID: shop.ID(), Kind: app.IconRemoved, At: at},
	}
	for _, e := range all {
		if err := repo.Add(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	got, err := repo.ListOfApp(ctx, shop.ID(), activity.Page{Limit: 5})
	if err != nil || len(got) != 2 || got[0].ID != all[1].ID || got[0].Kind != app.IconRemoved || !got[0].At.Equal(at) || got[1].UserID != by || got[1].Client != from {
		t.Fatalf("got %+v, %v", got, err)
	}
	got, err = repo.ListOfApp(ctx, shop.ID(), activity.Page{Before: all[1].ID, Limit: 5})
	if err != nil || len(got) != 1 || got[0].ID != all[0].ID {
		t.Fatalf("before the last: %+v, %v", got, err)
	}
	// What a user did stays when they go, without them.
	if _, err := db.Exec(ctx, `DELETE FROM users WHERE id = @id`, cask.Args{"id": by}); err != nil {
		t.Fatal(err)
	}
	if got, err = repo.ListOfApp(ctx, shop.ID(), activity.Page{Limit: 5}); err != nil || len(got) != 2 || got[1].UserID != (uuid.UUID{}) {
		t.Fatalf("after its user is gone: %+v, %v", got, err)
	}
	if n, err := repo.DeleteBefore(ctx, at); err != nil || n != 1 {
		t.Fatalf("%d deleted, %v", n, err)
	}
}
