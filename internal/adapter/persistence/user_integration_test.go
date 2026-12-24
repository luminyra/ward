//go:build integration

package persistence_test

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestUserRepository(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	apps := persistence.NewAppRepository(db)
	newApp := func() uuid.UUID {
		a, _ := app.New(uuid.NewV7(), "Shop", time.Now())
		if err := apps.Add(t.Context(), a); err != nil {
			t.Fatal(err)
		}
		return a.ID()
	}
	shop, blog := newApp(), newApp()
	repo := persistence.NewUserRepository(db)
	add := func(appID uuid.UUID, address string) error {
		email, err := user.ParseEmail(address)
		if err != nil {
			t.Fatal(err)
		}
		u, err := user.Register(uuid.NewV7(), appID, email.Identifier(), "", "hash", time.Now())
		if err != nil {
			t.Fatal(err)
		}
		return repo.Add(t.Context(), u)
	}

	if err := add(shop, "Ada@example.test"); err != nil {
		t.Fatal(err)
	}
	if err := add(shop, "ada@EXAMPLE.test"); !errors.Is(err, user.ErrEmailTaken) {
		t.Fatalf("got %v, want ErrEmailTaken for a case variant", err)
	}
	if err := add(blog, "ada@example.test"); err != nil {
		t.Fatalf("the same address in another app was refused: %v", err)
	}
	if err := add(uuid.NewV7(), "ada@example.test"); err == nil || errors.Is(err, user.ErrEmailTaken) {
		t.Fatalf("got %v, want a foreign key failure for an unknown app", err)
	}
}

func newUser(t *testing.T, db *cask.DB, appID uuid.UUID, address string) *user.User {
	t.Helper()
	email, _ := user.ParseEmail(address)
	u, err := user.Register(uuid.NewV7(), appID, email.Identifier(), "Ada", "hash", time.Now().UTC().Truncate(time.Microsecond))
	if err == nil {
		err = persistence.NewUserRepository(db).Add(t.Context(), u)
	}
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func TestUserLookupsAndUpdates(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	shop := newApp(t, db)
	ada := newUser(t, db, shop.ID(), "Ada@example.test")
	repo := persistence.NewUserRepository(db)

	email, _ := user.ParseEmail("ADA@EXAMPLE.TEST")
	found, err := repo.Find(ctx, shop.PoolID(), email.Identifier())
	if err != nil || found.ID() != ada.ID() || found.Email().String() != "Ada@example.test" || !found.CreatedAt().Equal(ada.CreatedAt()) {
		t.Fatalf("Find: %v", err)
	}
	if _, err := repo.Find(ctx, uuid.NewV7(), email.Identifier()); !errors.Is(err, user.ErrNotFound) {
		t.Fatal("a user was found in another app")
	}
	if err := repo.Update(ctx, ada.ID(), func(u *user.User) error {
		u.VerifyEmail(time.Now())
		u.SetPicture("ada.png")
		return u.ChangePassword("new hash")
	}); err != nil {
		t.Fatal(err)
	}
	got, err := repo.Get(ctx, ada.ID())
	if err != nil || got.PasswordHash() != "new hash" || !got.EmailVerified() || got.Picture() != "ada.png" {
		t.Fatalf("Get after Update: %v", err)
	}
	// Snapshots copy the verification time. A new pointer to the same
	// instant must not cause a delete and reinsert on an unrelated update.
	revision := func() string {
		var xmin string
		if err := db.Pool().QueryRowContext(ctx, `SELECT xmin::text FROM identifiers WHERE user_id = $1`, ada.ID()).Scan(&xmin); err != nil {
			t.Fatal(err)
		}
		return xmin
	}
	before := revision()
	if err := repo.Update(ctx, ada.ID(), func(u *user.User) error { return u.ChangePassword("new hash") }); err != nil {
		t.Fatal(err)
	}
	if revision() != before {
		t.Fatal("unchanged verified identifier was rewritten")
	}
	boom := errors.New("refused")
	if err := repo.Update(ctx, ada.ID(), func(u *user.User) error { return errors.Join(u.ChangePassword("lost"), boom) }); !errors.Is(err, boom) {
		t.Fatal("fn's error was lost")
	}
	if got, _ := repo.Get(ctx, ada.ID()); got.PasswordHash() != "new hash" {
		t.Fatal("a failed update was saved")
	}
	if _, err := repo.Get(ctx, uuid.NewV7()); !errors.Is(err, user.ErrNotFound) {
		t.Fatal("Get found an unknown user")
	}
	if err := repo.Update(ctx, uuid.NewV7(), func(*user.User) error { return nil }); !errors.Is(err, user.ErrNotFound) {
		t.Fatal("Update found an unknown user")
	}
}

func TestLinkTokenRepository(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	ada := newUser(t, db, newApp(t, db).ID(), "ada@example.test")
	repo := persistence.NewLinkTokenRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)

	first, firstPlain := user.IssueLinkToken(ada.ID(), user.ResetPassword, now)
	second, secondPlain := user.IssueLinkToken(ada.ID(), user.ResetPassword, now)
	verify, verifyPlain := user.IssueLinkToken(ada.ID(), user.VerifyEmail, now.Add(-48*time.Hour))
	for _, tok := range []*user.LinkToken{first, second, verify} {
		if err := repo.Replace(ctx, tok); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := repo.Take(ctx, seal.HashOpaqueToken(firstPlain), user.ResetPassword); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatal("a replaced token survived")
	}
	if _, err := repo.Take(ctx, seal.HashOpaqueToken(secondPlain), user.VerifyEmail); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatal("a token was taken for the wrong purpose")
	}
	if _, err := repo.Find(ctx, seal.HashOpaqueToken(secondPlain), user.VerifyEmail); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatal("a token was found for the wrong purpose")
	}
	// Find leaves the token for Take.
	for _, find := range []func(context.Context, [sha256.Size]byte, user.Purpose) (*user.LinkToken, error){repo.Find, repo.Find, repo.Take} {
		got, err := find(ctx, seal.HashOpaqueToken(secondPlain), user.ResetPassword)
		if err != nil || got.UserID() != ada.ID() || got.Digest() != second.Digest() || !got.ExpiresAt().Equal(second.ExpiresAt()) {
			t.Fatalf("Find or Take: %v", err)
		}
	}
	if _, err := repo.Find(ctx, seal.HashOpaqueToken(secondPlain), user.ResetPassword); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatal("a taken token was found")
	}
	if _, err := repo.Take(ctx, seal.HashOpaqueToken(secondPlain), user.ResetPassword); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatal("a token was taken twice")
	}
	if n, err := repo.DeleteExpired(ctx, now); err != nil || n != 1 {
		t.Fatalf("DeleteExpired removed %d: %v", n, err)
	}
	if _, err := repo.Take(ctx, seal.HashOpaqueToken(verifyPlain), user.VerifyEmail); !errors.Is(err, user.ErrInvalidLinkToken) {
		t.Fatal("an expired token survived")
	}
}

func TestUserLockHoldsOffUpdates(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	a, _ := app.New(uuid.NewV7(), "Shop", time.Now())
	if err := persistence.NewAppRepository(db).Add(ctx, a); err != nil {
		t.Fatal(err)
	}
	email, _ := user.ParseEmail("ada@example.test")
	u, err := user.Register(uuid.NewV7(), a.PoolID(), email.Identifier(), "", "hash", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	users := persistence.NewUserRepository(db)
	if err := users.Add(ctx, u); err != nil {
		t.Fatal(err)
	}

	updated := make(chan error, 1)
	err = db.Tx(ctx, func(txCtx context.Context) error {
		if _, err := users.Lock(txCtx, u.ID()); err != nil {
			return err
		}
		go func() {
			updated <- users.Update(ctx, u.ID(), func(u *user.User) error { return u.ChangePassword("new") })
		}()
		select {
		case err := <-updated:
			return fmt.Errorf("the update did not wait for the lock: %w", err)
		case <-time.After(200 * time.Millisecond):
			return nil
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := <-updated; err != nil {
		t.Fatal(err)
	}
	err = db.Tx(ctx, func(ctx context.Context) error {
		_, err := users.Lock(ctx, uuid.NewV7())
		return err
	})
	if !errors.Is(err, user.ErrNotFound) {
		t.Fatalf("got %v, want ErrNotFound", err)
	}
}
