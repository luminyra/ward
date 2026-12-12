//go:build integration

package persistence_test

import (
	"errors"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/internal/infrastructure/database/dbtest"
	"github.com/luminyra/ward/internal/pkg/token"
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
	if err := repo.UpdateByToken(ctx, token.Hash(first), func(found *session.Session) error {
		if found.ID() != s.ID() || found.UserID() != ada.ID() || !found.ExpiresAt().Equal(s.ExpiresAt()) {
			t.Fatal("the stored session does not match")
		}
		var err error
		second, err = found.Refresh(shop.ID(), token.Hash(first), now, policy)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	// The replaced token still finds the session, and its reuse ends it
	// even though fn fails.
	err := repo.UpdateByToken(ctx, token.Hash(first), func(found *session.Session) error {
		_, err := found.Refresh(shop.ID(), token.Hash(first), now, policy)
		return err
	})
	if !errors.Is(err, session.ErrInvalidToken) {
		t.Fatalf("got %v, want ErrInvalidToken", err)
	}
	if err := repo.UpdateByToken(ctx, token.Hash(second), func(found *session.Session) error {
		if found.EndedAt() == nil {
			t.Fatal("the end of the session was rolled back")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateByToken(ctx, token.Hash("unknown"), func(*session.Session) error { return nil }); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatal("an unknown token found a session")
	}

	// EndAllOfUser ends open sessions; DeleteExpired removes the dead.
	open, openToken := session.Start(uuid.NewV7(), shop.ID(), ada.ID(), now, policy)
	if err := repo.Add(ctx, open); err != nil {
		t.Fatal(err)
	}
	if err := repo.EndAllOfUser(ctx, ada.ID(), now); err != nil {
		t.Fatal(err)
	}
	if err := repo.UpdateByToken(ctx, token.Hash(openToken), func(found *session.Session) error {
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
	if err := repo.UpdateByToken(ctx, token.Hash(second), func(*session.Session) error { return nil }); !errors.Is(err, session.ErrInvalidToken) {
		t.Fatal("a deleted session's token still works")
	}
}
