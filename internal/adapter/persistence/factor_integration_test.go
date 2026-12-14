//go:build integration

package persistence_test

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/dbtest"
	"github.com/luminyra/ward/internal/adapter/secretbox"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/factor"
	"github.com/luminyra/ward/internal/domain/factor/factortest"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/domain/user"
)

// enrollee is an app and a user of it to keep factors for.
func enrollee(t *testing.T, db *cask.DB) (*app.App, *user.User) {
	t.Helper()
	a := app.Restore(uuid.NewV7(), "Shop", nil, app.EmailLinks{}, app.Webhook{}, time.Now())
	if err := persistence.NewAppRepository(db).Add(t.Context(), a); err != nil {
		t.Fatal(err)
	}
	claims := []user.Claim{{Identifier: user.RestoreEmail("ada@example.test").Identifier()}}
	u := user.Restore(uuid.NewV7(), a.PoolID(), claims, "Ada", "hash", user.Active, time.Now())
	if err := persistence.NewUserRepository(db).Add(t.Context(), u); err != nil {
		t.Fatal(err)
	}
	return a, u
}

func newBox(t *testing.T) *secretbox.Box {
	t.Helper()
	key := make([]byte, 32)
	_, _ = rand.Read(key)
	box, err := secretbox.New(base64.StdEncoding.EncodeToString(key))
	if err != nil {
		t.Fatal(err)
	}
	return box
}

func TestFactorRepository(t *testing.T) {
	db := dbtest.DB(t)
	ctx := t.Context()
	_, ada := enrollee(t, db)
	r := persistence.NewFactorRepository(db, newBox(t))
	id := ada.ID()

	if on, err := r.Enrolled(ctx, id); err != nil || on {
		t.Fatalf("enrolled %v, %v", on, err)
	}
	if _, err := r.TOTP(ctx, id); !errors.Is(err, factor.ErrNotEnrolled) {
		t.Fatalf("got %v", err)
	}
	if err := r.Remove(ctx, id); !errors.Is(err, factor.ErrNotEnrolled) {
		t.Fatalf("removing nothing: %v", err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	made := factor.NewTOTP(id, now)
	if err := r.PutTOTP(ctx, made); err != nil {
		t.Fatal(err)
	}
	if on, _ := r.Enrolled(ctx, id); on {
		t.Fatal("an unconfirmed authenticator is on")
	}
	// The database holds no secret anyone can read.
	sealed, err := db.Get[[]byte](ctx, `SELECT secret FROM totp_factors`, cask.Args{})
	if err != nil || len(sealed) <= len(made.Secret()) || slices.Equal(sealed, made.Secret()) {
		t.Fatalf("stored %x, %v", sealed, err)
	}
	wrong := errors.New("refused")
	if err := r.UpdateTOTP(ctx, id, func(*factor.TOTP) error { return wrong }); !errors.Is(err, wrong) {
		t.Fatalf("got %v", err)
	}
	code := factortest.Code(made.Secret(), now)
	if err := r.UpdateTOTP(ctx, id, func(f *factor.TOTP) error { return f.Verify(code, now) }); err != nil {
		t.Fatal(err)
	}
	kept, err := r.TOTP(ctx, id)
	if err != nil || !slices.Equal(kept.Secret(), made.Secret()) || !kept.Confirmed() || kept.LastStep() == 0 || !kept.CreatedAt().Equal(now) {
		t.Fatalf("got %+v, %v", kept, err)
	}
	if err := r.UpdateTOTP(ctx, id, func(f *factor.TOTP) error { return f.Verify(code, now) }); !errors.Is(err, factor.ErrInvalidCode) {
		t.Fatalf("a code used twice: %v", err)
	}

	codes, digests := factor.NewRecoveryCodes()
	if err := r.PutRecoveryCodes(ctx, id, digests); err != nil {
		t.Fatal(err)
	}
	// Only one of many entries of a code finds it.
	var (
		wg    sync.WaitGroup
		found = make(chan int, 8)
	)
	for range cap(found) {
		wg.Go(func() {
			left, err := r.UseRecoveryCode(ctx, id, factor.RecoveryDigest(codes[0]))
			switch {
			case err == nil:
				found <- left
			case !errors.Is(err, factor.ErrInvalidCode):
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if len(found) != 1 || <-found != len(codes)-1 {
		t.Fatal("a recovery code was not used once")
	}

	// Without the key nothing is read, but the factor is still asked for, and
	// can be removed.
	locked := persistence.NewFactorRepository(db, nil)
	if on, err := locked.Enrolled(ctx, id); err != nil || !on {
		t.Fatalf("enrolled %v, %v", on, err)
	}
	if _, err := locked.TOTP(ctx, id); !errors.Is(err, factor.ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
	if err := locked.PutTOTP(ctx, made); !errors.Is(err, factor.ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
	if _, err := persistence.NewFactorRepository(db, newBox(t)).TOTP(ctx, id); !errors.Is(err, factor.ErrUnavailable) {
		t.Fatal("another key opened the secret")
	}
	if err := locked.Remove(ctx, id); err != nil {
		t.Fatal(err)
	}
	if left, err := r.RecoveryCodesLeft(ctx, id); err != nil || left != 0 {
		t.Fatalf("%d codes left, %v", left, err)
	}

	// A deleted user's factors go too.
	if err := r.PutTOTP(ctx, made); err != nil {
		t.Fatal(err)
	}
	if err := r.PutRecoveryCodes(ctx, id, digests); err != nil {
		t.Fatal(err)
	}
	if err := persistence.NewUserRepository(db).Delete(ctx, id); err != nil {
		t.Fatal(err)
	}
	if _, err := r.TOTP(ctx, id); !errors.Is(err, factor.ErrNotEnrolled) {
		t.Fatalf("got %v", err)
	}
}

func TestPendingRepository(t *testing.T) {
	db := dbtest.DB(t)
	ctx := t.Context()
	a, ada := enrollee(t, db)
	r := persistence.NewPendingRepository(db)
	now := time.Now()
	device := session.Device{ID: "d", Platform: session.IOS, Name: "Phone", Model: "iPhone16,2", AppVersion: "1.2"}
	waiting := factor.NewPending(uuid.NewV7(), a.ID(), ada.ID(), "hash", device, now)
	if err := r.Add(ctx, waiting); err != nil {
		t.Fatal(err)
	}
	found, err := r.Find(ctx, a.ID(), waiting.ID())
	if err != nil || found.UserID() != ada.ID() || found.Device() != device || found.Check(now, "hash") != nil || found.Check(now, "other") == nil {
		t.Fatalf("got %+v, %v", found, err)
	}
	if _, err := r.Find(ctx, uuid.NewV7(), waiting.ID()); !errors.Is(err, factor.ErrNoPending) {
		t.Fatalf("another app: %v", err)
	}

	// Tries made at once are all counted, and a failed one stays counted.
	wrong := errors.New("wrong code")
	var wg sync.WaitGroup
	refused := make(chan error, 12)
	for range cap(refused) {
		wg.Go(func() {
			_, err := r.Use(ctx, a.ID(), waiting.ID(), func(_ context.Context, p *factor.Pending) error {
				if err := p.Try(now, "hash"); err != nil {
					return err
				}
				return wrong
			})
			refused <- err
		})
	}
	wg.Wait()
	close(refused)
	counts := map[error]int{}
	for err := range refused {
		counts[err]++
	}
	if counts[wrong] != 5 || counts[factor.ErrNoPending] != 7 {
		t.Fatalf("got %v", counts)
	}

	another := factor.NewPending(uuid.NewV7(), a.ID(), ada.ID(), "hash", session.Device{}, now)
	if err := r.Add(ctx, another); err != nil {
		t.Fatal(err)
	}
	if used, err := r.Use(ctx, a.ID(), another.ID(), func(context.Context, *factor.Pending) error { return nil }); err != nil || used.ID() != another.ID() {
		t.Fatalf("got %v", err)
	}
	if _, err := r.Find(ctx, a.ID(), another.ID()); !errors.Is(err, factor.ErrNoPending) {
		t.Fatalf("a used one: %v", err)
	}
	third := factor.NewPending(uuid.NewV7(), a.ID(), ada.ID(), "hash", session.Device{}, now)
	if err := r.Add(ctx, third); err != nil {
		t.Fatal(err)
	}
	if err := r.DeleteAllOfUser(ctx, ada.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Find(ctx, a.ID(), third.ID()); !errors.Is(err, factor.ErrNoPending) {
		t.Fatalf("a forgotten one: %v", err)
	}
	if err := r.Add(ctx, factor.NewPending(uuid.NewV7(), a.ID(), ada.ID(), "hash", session.Device{}, now)); err != nil {
		t.Fatal(err)
	}
	if n, err := r.DeleteExpired(ctx, now.Add(factor.PendingLifetime+time.Second)); err != nil || n != 1 {
		t.Fatalf("deleted %d, %v", n, err)
	}
}
