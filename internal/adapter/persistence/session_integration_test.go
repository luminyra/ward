//go:build integration

package persistence_test

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/session"
)

func TestSessionRepository(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	shop := newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	repo := persistence.NewSessionRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	policy := session.Policy{Idle: time.Hour, Lifetime: 2 * time.Hour}

	s, first := session.Start(uuid.NewV7(), shop.ID(), ada.ID(), now, policy)
	s.AuthenticatedOn(now.Add(-time.Hour))
	if err := repo.Add(ctx, s); err != nil {
		t.Fatal(err)
	}
	var second string
	if err := repo.UpdateByToken(ctx, seal.HashOpaqueToken(first), func(_ context.Context, found *session.Session, presented session.Presented) error {
		if found.ID() != s.ID() || found.UserID() != ada.ID() || !found.ExpiresAt().Equal(s.ExpiresAt()) {
			t.Fatal("the stored session does not match")
		}
		if !found.AuthenticatedAt().Equal(now.Add(-time.Hour)) {
			t.Fatal("when the user signed in was lost:", found.AuthenticatedAt())
		}
		var err error
		second, err = found.Refresh(shop.ID(), presented, now, policy)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// The replaced token still finds the session, and its reuse ends it
	// even though fn fails.
	err := repo.UpdateByToken(ctx, seal.HashOpaqueToken(first), func(_ context.Context, found *session.Session, presented session.Presented) error {
		_, err := found.Refresh(shop.ID(), presented, now, policy)
		return err
	})
	if !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("got %v, want ErrInvalidToken", err)
	}
	if err := repo.UpdateByToken(ctx, seal.HashOpaqueToken(second), func(_ context.Context, found *session.Session, presented session.Presented) error {
		if found.EndedAt() == nil || found.EndReason() != session.TokenReused {
			t.Fatal("the end of the session was rolled back")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateByToken(ctx, seal.HashOpaqueToken("unknown"), func(context.Context, *session.Session, session.Presented) error { return nil }); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatal("an unknown token found a session")
	}

	// EndAllOfUser ends open sessions; DeleteExpired removes the dead.
	open, openToken := session.Start(uuid.NewV7(), shop.ID(), ada.ID(), now, policy)
	if err := repo.Add(ctx, open); err != nil {
		t.Fatal(err)
	}
	if _, err := repo.EndAllOfUser(ctx, ada.ID(), uuid.UUID{}, now, session.PasswordReset); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateByToken(ctx, seal.HashOpaqueToken(openToken), func(_ context.Context, found *session.Session, presented session.Presented) error {
		if found.EndedAt() == nil {
			t.Fatal("EndAllOfUser left a session open")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if n, err := repo.DeleteExpired(ctx, now); err != nil || n != 0 {
		t.Fatalf("freshly ended sessions were deleted: %d, %v", n, err)
	}
	if n, err := repo.DeleteExpired(ctx, now.Add(25*time.Hour)); err != nil || n != 2 {
		t.Fatalf("DeleteExpired removed %d: %v", n, err)
	}
	if err := repo.UpdateByToken(ctx, seal.HashOpaqueToken(second), func(context.Context, *session.Session, session.Presented) error { return nil }); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatal("a deleted session's token still works")
	}
}

// fn reads through the context it is given in the session's transaction,
// so an update needs one connection even when the pool has no other.
func TestSessionRepositoryUpdateByTokenSharesItsConnection(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	shop := newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	users := persistence.NewUserRepository(db)
	repo := persistence.NewSessionRepository(db)
	s, refresh := session.Start(uuid.NewV7(), shop.ID(), ada.ID(), time.Now().UTC(), session.Policy{Idle: time.Hour, Lifetime: 2 * time.Hour})
	if err := repo.Add(t.Context(), s); err != nil {
		t.Fatal(err)
	}
	db.Pool().SetMaxOpenConns(1)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	if err := repo.UpdateByToken(ctx, seal.HashOpaqueToken(refresh), func(ctx context.Context, found *session.Session, _ session.Presented) error {
		_, err := users.Get(ctx, found.UserID())
		return err
	}); err != nil {
		t.Fatalf("a read in fn waited for a second connection: %v", err)
	}
}

// The repository records when tokens are replaced: a rotation replaces
// every current token, and a refresh in the reuse grace replaces none.
func TestSessionRepositoryRecordsReplacedTokens(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	shop := newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	repo := persistence.NewSessionRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	policy := session.Policy{Idle: time.Hour, Lifetime: 2 * time.Hour, ReuseGrace: 10 * time.Second}
	s, first := session.Start(uuid.NewV7(), shop.ID(), ada.ID(), now, policy)
	s.AuthenticatedOn(now.Add(-time.Hour))
	if err := repo.Add(ctx, s); err != nil {
		t.Fatal(err)
	}
	refresh := func(plain string, at time.Time) (string, session.Presented, error) {
		var next string
		var seen session.Presented
		err := repo.UpdateByToken(ctx, seal.HashOpaqueToken(plain), func(_ context.Context, found *session.Session, presented session.Presented) error {
			seen = presented
			var err error
			next, err = found.Refresh(shop.ID(), presented, at, policy)
			return err
		})
		return next, seen, err
	}
	second, seen, err := refresh(first, now)
	if err != nil || seen.ReplacedAt != nil {
		t.Fatalf("the first token was not current: %v, %v", seen.ReplacedAt, err)
	}
	third, seen, err := refresh(first, now.Add(5*time.Second))
	if err != nil || seen.ReplacedAt == nil || !seen.ReplacedAt.Equal(now) {
		t.Fatalf("the replaced token in the grace: %v, %v", seen.ReplacedAt, err)
	}
	// second and third are both current: using second replaces both.
	if _, seen, err := refresh(second, now.Add(6*time.Second)); err != nil || seen.ReplacedAt != nil {
		t.Fatalf("a token of the grace was not current: %v, %v", seen.ReplacedAt, err)
	}
	if _, seen, err := refresh(third, now.Add(7*time.Second)); err != nil || seen.ReplacedAt == nil || !seen.ReplacedAt.Equal(now.Add(6*time.Second)) {
		t.Fatalf("the rotation did not replace every current token: %v, %v", seen.ReplacedAt, err)
	}
	if _, _, err := refresh(first, now.Add(time.Minute)); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("got %v, want ErrInvalidToken after the grace", err)
	}
}

// Sessions keep their device and why they ended.
func TestSessionRepositoryDevicesAndEnding(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	shop := newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	repo := persistence.NewSessionRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	policy := session.Policy{Idle: time.Hour, Lifetime: 2 * time.Hour}
	start := func(userID uuid.UUID, d session.Device, at time.Time) *session.Session {
		t.Helper()
		s, _ := session.Start(uuid.NewV7(), shop.ID(), userID, at, policy)
		s.SetDevice(d)
		if err := repo.Add(ctx, s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	device := session.Device{ID: "d-1", Platform: session.Android, Name: "Pixel", Model: "Pixel 9", AppVersion: "3.1"}
	phone := start(ada.ID(), device, now)
	laptop := start(ada.ID(), session.Device{}, now)
	got, err := repo.Get(ctx, phone.ID())
	if err != nil || got.Device() != device {
		t.Fatalf("got %+v, %v", got, err)
	}
	if err := repo.Update(ctx, uuid.NewV7(), func(context.Context, *session.Session) error { return nil }); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("an unknown session: %v", err)
	}
	// An ended session comes back with its reason.
	if _, err := repo.End(ctx, ada.ID(), laptop.ID(), now, session.Revoked); err != nil {
		t.Fatal(err)
	}
	if got, err := repo.Get(ctx, laptop.ID()); err != nil || got.EndReason() != session.Revoked || !got.EndedAt().Equal(now) {
		t.Fatalf("got %+v, %v", got, err)
	}

	// Housekeeping ends sessions whose refresh token expired, at its
	// expiry, a batch at a time.
	later := now.Add(policy.Idle)
	old := start(ada.ID(), session.Device{}, now.Add(-time.Minute))
	first, err := repo.EndExpired(ctx, later, 1)
	if err != nil || len(first) != 1 || first[0].ID() != old.ID() || !first[0].EndedAt().Equal(old.TokenExpiresAt()) ||
		first[0].EndReason() != session.Expired {
		t.Fatalf("first batch: %v, %v", first, err)
	}
	rest, err := repo.EndExpired(ctx, later, 1)
	if err != nil || len(rest) != 1 {
		t.Fatalf("second batch: %v, %v", rest, err)
	}
	if none, err := repo.EndExpired(ctx, later, 2); err != nil || len(none) != 0 {
		t.Fatalf("third batch: %v, %v", none, err)
	}
}
