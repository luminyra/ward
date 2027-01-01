//go:build integration

package persistence_test

import (
	"errors"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/challenge"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestChallengeRepository(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	repo := persistence.NewChallengeRepository(db)
	shop := newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	now := time.Now().UTC().Truncate(time.Microsecond)
	address := user.RestoreEmail("Ada@example.test").Identifier()
	issue := func(userID uuid.UUID, purpose challenge.Purpose) (*challenge.Challenge, string) {
		t.Helper()
		c, code := challenge.New(uuid.NewV7(), shop.ID(), userID, purpose, address, now, challenge.Policy{})
		if err := repo.Add(ctx, c); err != nil {
			t.Fatal(err)
		}
		return c, code
	}
	try := func(c *challenge.Challenge, code string) (*challenge.Challenge, error) {
		return repo.Use(ctx, shop.ID(), c.ID(), func(c *challenge.Challenge) error { return c.Try(code, now, challenge.Policy{}) })
	}

	earlier, earlierCode := issue(uuid.UUID{}, challenge.SignIn)
	signIn, code := issue(uuid.UUID{}, challenge.SignIn)
	mine, myCode := issue(ada.ID(), challenge.ChangePhone)
	// An earlier code to the same destination keeps working.
	if found, err := repo.Find(ctx, shop.ID(), earlier.ID()); err != nil || found.To().String() != "Ada@example.test" {
		t.Fatalf("find: %v", err)
	}
	if _, err := try(earlier, earlierCode); err != nil {
		t.Fatalf("an earlier code: %v", err)
	}
	if _, err := repo.Find(ctx, shop.ID(), earlier.ID()); !errors.Is(err, challenge.ErrInvalidCode) {
		t.Fatalf("a used code: %v", err)
	}
	if _, err := repo.Use(ctx, uuid.NewV7(), signIn.ID(), func(*challenge.Challenge) error { return nil }); !errors.Is(err, challenge.ErrInvalidCode) {
		t.Fatalf("another app's challenge: %v", err)
	}

	// Tries made at once are counted one after another, and no more than
	// allowed reach the code.
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		reached int
	)
	for range 4 * challenge.MaxAttempts {
		wg.Go(func() {
			_, err := repo.Use(ctx, shop.ID(), signIn.ID(), func(c *challenge.Challenge) error {
				before := c.Attempts()
				err := c.Try("wrong", now, challenge.Policy{})
				if c.Attempts() > before {
					mu.Lock()
					reached++
					mu.Unlock()
				}
				return err
			})
			if !errors.Is(err, challenge.ErrInvalidCode) {
				t.Errorf("a wrong code: %v", err)
			}
		})
	}
	wg.Wait()
	if reached != challenge.MaxAttempts {
		t.Fatalf("the code was tried %d times", reached)
	}
	if _, err := try(signIn, code); !errors.Is(err, challenge.ErrInvalidCode) {
		t.Fatalf("a spent code: %v", err)
	}

	used, err := try(mine, myCode)
	if err != nil || used.UserID() != ada.ID() || used.Purpose() != challenge.ChangePhone || used.To().String() != "Ada@example.test" ||
		used.To().Kind() != user.EmailKind || !used.ExpiresAt().Equal(mine.ExpiresAt()) {
		t.Fatalf("got %+v, %v", used, err)
	}
	if _, err := try(mine, myCode); !errors.Is(err, challenge.ErrInvalidCode) {
		t.Fatalf("a code used twice: %v", err)
	}

	// Expired challenges are swept, and a user's go with the user.
	if n, err := repo.DeleteExpired(ctx, now); err != nil || n != 0 {
		t.Fatalf("swept %d, %v", n, err)
	}
	if n, err := repo.DeleteExpired(ctx, now.Add(challenge.Lifetime)); err != nil || n != 1 {
		t.Fatalf("swept %d, %v", n, err)
	}
	last, lastCode := issue(ada.ID(), challenge.ChangePhone)
	if err := persistence.NewUserRepository(db).Delete(ctx, ada.ID()); err != nil {
		t.Fatal(err)
	}
	if _, err := try(last, lastCode); !errors.Is(err, challenge.ErrInvalidCode) {
		t.Fatalf("a deleted user's code: %v", err)
	}
}
