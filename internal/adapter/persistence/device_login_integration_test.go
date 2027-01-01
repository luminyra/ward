//go:build integration

package persistence_test

import (
	"errors"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/devicelogin"
	"github.com/luminyra/ward/internal/domain/session"
)

func TestDeviceLoginRepository(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	repo := persistence.NewDeviceLoginRepository(db)
	shop := newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	now := time.Now().UTC().Truncate(time.Microsecond)
	device := session.Device{ID: "mac-1", Platform: session.MacOS, Name: "Ada's Mac", Model: "Mac16,1", AppVersion: "1.2.3"}
	begin := func(method devicelogin.Method) (l *devicelogin.Login, code, secret string) {
		t.Helper()
		l, code, secret, err := devicelogin.Begin(shop.ID(), method, device, activity.Client{IP: "203.0.113.7", UserAgent: "desktop"}, now, devicelogin.Lifetime)
		if err == nil {
			err = repo.Add(ctx, l)
		}
		if err != nil {
			t.Fatal(err)
		}
		return l, code, secret
	}

	l, code, secret := begin(devicelogin.Scan)
	got, err := repo.BySecret(ctx, seal.HashOpaqueToken(secret))
	if err != nil {
		t.Fatal(err)
	}
	got.CreatedAt, got.ExpiresAt = got.CreatedAt.UTC(), got.ExpiresAt.UTC()
	if !reflect.DeepEqual(got, l) {
		t.Fatalf("got %+v\nwant %+v", got, l)
	}
	// The code finds nothing where the secret is asked for, nor the reverse.
	if _, err := repo.BySecret(ctx, seal.HashOpaqueToken(code)); !errors.Is(err, devicelogin.ErrInvalid) {
		t.Fatalf("by the code: %v", err)
	}
	keep := func(*devicelogin.Login) error { return nil }
	if err := repo.UpdateByCode(ctx, seal.HashOpaqueToken(secret), keep); !errors.Is(err, devicelogin.ErrInvalid) {
		t.Fatalf("by the secret: %v", err)
	}
	failed := errors.New("refused")
	if err := repo.UpdateByCode(ctx, l.Code, func(l *devicelogin.Login) error {
		l.State = devicelogin.Cancelled
		return failed
	}); !errors.Is(err, failed) {
		t.Fatal(err)
	}

	phone := uuid.NewV7()
	if err := repo.UpdateByCode(ctx, l.Code, func(l *devicelogin.Login) error { return l.Claim(shop.ID(), ada.ID(), now) }); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateByCode(ctx, l.Code, func(l *devicelogin.Login) error {
		_, err := l.Approve(shop.ID(), ada.ID(), phone, l.Number, now)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.BySecret(ctx, l.Secret); err != nil || got.State != devicelogin.Approved || got.UserID != ada.ID() || got.SessionID != phone ||
		!got.ExpiresAt.Equal(now.Add(devicelogin.RedeemWithin)) {
		t.Fatalf("got %+v, %v", got, err)
	}
	// Of redemptions made at once, one succeeds.
	var (
		wg   sync.WaitGroup
		done atomic.Int32
	)
	for range 20 {
		wg.Go(func() {
			err := repo.UpdateBySecret(ctx, l.Secret, func(l *devicelogin.Login) error { return l.Redeem(shop.ID(), "", now) })
			if err == nil {
				done.Add(1)
			} else if !errors.Is(err, devicelogin.ErrInvalid) {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if done.Load() != 1 {
		t.Fatalf("redeemed %d times", done.Load())
	}

	browser, _, _ := begin(devicelogin.Browser)
	var completion string
	if err := repo.UpdateByCode(ctx, browser.Code, func(l *devicelogin.Login) error {
		err := l.Claim(shop.ID(), ada.ID(), now)
		if err == nil {
			completion, err = l.Approve(shop.ID(), ada.ID(), phone, 0, now)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.BySecret(ctx, browser.Secret); err != nil || got.Numbers != nil || got.Redeemable(shop.ID(), completion, now) != nil {
		t.Fatalf("got %+v, %v", got, err)
	}

	begin(devicelogin.Scan)
	if n, err := repo.DeleteExpired(ctx, now.Add(devicelogin.RedeemWithin)); err != nil || n != 2 {
		t.Fatalf("swept %d, %v", n, err)
	}
	last, _, _ := begin(devicelogin.Scan)
	if err := repo.UpdateByCode(ctx, last.Code, func(l *devicelogin.Login) error { return l.Claim(shop.ID(), ada.ID(), now) }); err != nil {
		t.Fatal(err)
	}
	if err := persistence.NewUserRepository(db).Delete(ctx, ada.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.BySecret(ctx, last.Secret); !errors.Is(err, devicelogin.ErrInvalid) {
		t.Fatalf("of a deleted user: %v", err)
	}
}
