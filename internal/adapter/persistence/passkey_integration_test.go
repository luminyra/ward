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
	"github.com/luminyra/ward/internal/domain/passkey"
)

func TestPasskeyRepository(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	_, ada := enrollee(t, db)
	r := persistence.NewPasskeyRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	first := passkey.Restore(uuid.NewV7(), ada.ID(), "example.com", []byte("one"), []byte("key"), 0, "phone", now, nil)
	second := passkey.Restore(uuid.NewV7(), ada.ID(), "example.com", []byte("two"), []byte("key"), 4294967295, "laptop", now.Add(time.Second), &now)
	for _, p := range []*passkey.Passkey{second, first} {
		if err := r.Add(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	again := passkey.Restore(uuid.NewV7(), ada.ID(), "example.com", []byte("one"), []byte("key"), 0, "", now, nil)
	if err := r.Add(ctx, again); !errors.Is(err, passkey.ErrExists) {
		t.Fatalf("the same credential: %v", err)
	}

	found, err := r.Find(ctx, "example.com", []byte("two"))
	if err != nil || found.ID() != second.ID() || found.SignCount() != 4294967295 || !found.LastUsedAt().Equal(now) ||
		found.Name() != "laptop" || !slices.Equal(found.PublicKey(), []byte("key")) {
		t.Fatalf("got %+v, %v", found, err)
	}
	if _, err := r.Find(ctx, "other.test", []byte("two")); !errors.Is(err, passkey.ErrNotFound) {
		t.Fatalf("another domain: %v", err)
	}
	later := now.Add(time.Hour)
	used := passkey.Restore(first.ID(), ada.ID(), "example.com", []byte("one"), []byte("key"), 9, "phone", now, &later)
	if err := r.Used(ctx, used); err != nil {
		t.Fatal(err)
	}
	all, err := r.OfUser(ctx, ada.ID())
	if err != nil || len(all) != 2 || all[0].ID() != first.ID() || all[0].SignCount() != 9 || !all[0].LastUsedAt().Equal(later) {
		t.Fatalf("got %v, %v", all, err)
	}

	if err := r.Delete(ctx, uuid.NewV7(), first.ID()); !errors.Is(err, passkey.ErrNotFound) {
		t.Fatalf("another user's: %v", err)
	}
	if err := r.Delete(ctx, ada.ID(), first.ID()); err != nil {
		t.Fatal(err)
	}
	if n, err := r.DeleteAllOfUser(ctx, ada.ID()); err != nil || n != 1 {
		t.Fatalf("removed %d, %v", n, err)
	}
}

func TestPasskeyChallengeRepository(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	a, ada := enrollee(t, db)
	r := persistence.NewPasskeyChallengeRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	c := passkey.NewRegistrationChallenge(a.ID(), ada.ID(), uuid.NewV7(), now)
	if err := r.Add(ctx, c); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Take(ctx, uuid.NewV7(), c.ID()); !errors.Is(err, passkey.ErrNoChallenge) {
		t.Fatalf("another app: %v", err)
	}
	taken, err := r.Take(ctx, a.ID(), c.ID())
	if err != nil || !taken.For(ada.ID(), c.SessionID()) || !slices.Equal(taken.Value(), c.Value()) || !taken.ExpiresAt().Equal(c.ExpiresAt()) {
		t.Fatalf("got %+v, %v", taken, err)
	}
	if _, err := r.Take(ctx, a.ID(), c.ID()); !errors.Is(err, passkey.ErrNoChallenge) {
		t.Fatalf("twice: %v", err)
	}

	for _, at := range []time.Time{now, now.Add(time.Hour)} {
		if err := r.Add(ctx, passkey.NewSignInChallenge(a.ID(), at)); err != nil {
			t.Fatal(err)
		}
	}
	if n, err := r.DeleteExpired(ctx, now.Add(passkey.ChallengeLifetime)); err != nil || n != 1 {
		t.Fatalf("swept %d, %v", n, err)
	}
}
