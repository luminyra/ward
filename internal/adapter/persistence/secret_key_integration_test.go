//go:build integration

package persistence_test

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/app"
)

func TestSecretKeys(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	keys, rm := persistence.NewSecretKeyRepository(db), persistence.NewAppReadModel(db)
	ctx := t.Context()
	shop, blog := newApp(t, db), newApp(t, db)

	secret := app.GenerateSecretKey()
	k, _ := app.NewSecretKey(uuid.NewV7(), shop.ID(), secret, time.Now())
	if err := keys.Add(ctx, k); err != nil {
		t.Fatal(err)
	}
	digest, _ := app.DigestOf(secret)
	if got, err := rm.AppBySecretKey(ctx, digest); err != nil || got.ID() != shop.ID() {
		t.Fatalf("got %v, %v", got, err)
	}

	revoke := func(appID uuid.UUID) error {
		return keys.Update(ctx, appID, k.ID(), func(k *app.SecretKey) error {
			k.Revoke(time.Now())
			return nil
		})
	}
	if err := revoke(blog.ID()); !errors.Is(err, app.ErrSecretKeyNotFound) {
		t.Fatalf("another app revoked the key: %v", err)
	}
	failure := errors.New("rejected")
	if err := keys.Update(ctx, shop.ID(), k.ID(), func(*app.SecretKey) error { return failure }); !errors.Is(err, failure) {
		t.Fatal("an update's failure was lost")
	}
	if err := revoke(shop.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := rm.AppBySecretKey(ctx, digest); !errors.Is(err, app.ErrNotFound) {
		t.Fatalf("a revoked key still authenticates: %v", err)
	}

	list, err := rm.SecretKeysOfApp(ctx, shop.ID())
	if err != nil || len(list) != 1 || list[0].Hint() != secret[len(secret)-4:] || list[0].RevokedAt() == nil || list[0].Digest() != digest {
		t.Fatalf("got %v, %v", list, err)
	}
	if list, err := rm.SecretKeysOfApp(ctx, blog.ID()); err != nil || len(list) != 0 {
		t.Fatalf("got %v, %v", list, err)
	}
}
