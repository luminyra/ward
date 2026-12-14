//go:build integration

package persistence_test

import (
	"context"
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/dbtest"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/token"
)

func TestSessionRepository(t *testing.T) {
	db := dbtest.DB(t)
	ctx := t.Context()
	shop := newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	repo := persistence.NewSessionRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	policy := session.Policy{Idle: time.Hour, Lifetime: 2 * time.Hour}

	s, first := session.Start(uuid.NewV7(), shop.ID(), ada.ID(), now, policy)
	if err := repo.Add(ctx, s); err != nil {
		t.Fatal(err)
	}
	var second string
	if err := repo.UpdateByToken(ctx, token.Hash(first), func(_ context.Context, found *session.Session, presented session.Presented) error {
		if found.ID() != s.ID() || found.UserID() != ada.ID() || !found.ExpiresAt().Equal(s.ExpiresAt()) {
			t.Fatal("the stored session does not match")
		}
		var err error
		second, err = found.Refresh(shop.ID(), presented, now, policy)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// The replaced token still finds the session, and its reuse ends it
	// even though fn fails.
	err := repo.UpdateByToken(ctx, token.Hash(first), func(_ context.Context, found *session.Session, presented session.Presented) error {
		_, err := found.Refresh(shop.ID(), presented, now, policy)
		return err
	})
	if !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("got %v, want ErrInvalidToken", err)
	}
	if err := repo.UpdateByToken(ctx, token.Hash(second), func(_ context.Context, found *session.Session, presented session.Presented) error {
		if found.EndedAt() == nil {
			t.Fatal("the end of the session was rolled back")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateByToken(ctx, token.Hash("unknown"), func(context.Context, *session.Session, session.Presented) error { return nil }); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatal("an unknown token found a session")
	}

	// EndAllOfUser ends open sessions; DeleteExpired removes the dead.
	open, openToken := session.Start(uuid.NewV7(), shop.ID(), ada.ID(), now, policy)
	if err := repo.Add(ctx, open); err != nil {
		t.Fatal(err)
	}
	if err := repo.EndAllOfUser(ctx, ada.ID(), uuid.UUID{}, now); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateByToken(ctx, token.Hash(openToken), func(_ context.Context, found *session.Session, presented session.Presented) error {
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
	if err := repo.UpdateByToken(ctx, token.Hash(second), func(context.Context, *session.Session, session.Presented) error { return nil }); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatal("a deleted session's token still works")
	}
}

// fn reads through the context it is given in the session's transaction,
// so an update needs one connection even when the pool has no other.
func TestSessionRepositoryUpdateByTokenSharesItsConnection(t *testing.T) {
	db := dbtest.DB(t)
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
	if err := repo.UpdateByToken(ctx, token.Hash(refresh), func(ctx context.Context, found *session.Session, _ session.Presented) error {
		_, err := users.Get(ctx, found.UserID())
		return err
	}); err != nil {
		t.Fatalf("a read in fn waited for a second connection: %v", err)
	}
}

// The repository records when tokens are replaced: a rotation replaces
// every current token, and a refresh in the reuse grace replaces none.
func TestSessionRepositoryRecordsReplacedTokens(t *testing.T) {
	db := dbtest.DB(t)
	ctx := t.Context()
	shop := newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	repo := persistence.NewSessionRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	policy := session.Policy{Idle: time.Hour, Lifetime: 2 * time.Hour, ReuseGrace: 10 * time.Second}
	s, first := session.Start(uuid.NewV7(), shop.ID(), ada.ID(), now, policy)
	if err := repo.Add(ctx, s); err != nil {
		t.Fatal(err)
	}
	refresh := func(plain string, at time.Time) (string, session.Presented, error) {
		var next string
		var seen session.Presented
		err := repo.UpdateByToken(ctx, token.Hash(plain), func(_ context.Context, found *session.Session, presented session.Presented) error {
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
