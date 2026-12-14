//go:build integration

package persistence_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/dbtest"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/token"
)

// A sign-out records an event while it holds the session, and a change to
// the account ends the session while it holds the user. The two can
// deadlock, which the sign-out must survive like any other transaction.
func TestSessionRepositoryUpdateByTokenRetriesADeadlock(t *testing.T) {
	db := dbtest.DB(t)
	ctx := t.Context()
	shop := newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	users, sessions := persistence.NewUserRepository(db), persistence.NewSessionRepository(db)
	events := persistence.NewEventRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	s, refresh := session.Start(uuid.NewV7(), shop.ID(), ada.ID(), now, session.Policy{Idle: time.Hour, Lifetime: time.Hour})
	if err := sessions.Add(ctx, s); err != nil {
		t.Fatal(err)
	}

	// Another error of fn saves nothing.
	broken := errors.New("broken")
	err := sessions.UpdateByToken(ctx, token.Hash(refresh), func(_ context.Context, found *session.Session, _ session.Presented) error {
		found.End(now)
		return broken
	})
	if got, getErr := sessions.Get(ctx, s.ID()); !errors.Is(err, broken) || getErr != nil || got.EndedAt() != nil {
		t.Fatalf("got %v, %v", err, getErr)
	}

	userLocked, sessionLocked := make(chan struct{}), make(chan struct{})
	holdsUser := sync.OnceFunc(func() { close(userLocked) })
	holdsSession := sync.OnceFunc(func() { close(sessionLocked) })
	changed := make(chan error, 1)
	go func() {
		changed <- db.Tx(ctx, func(ctx context.Context) error {
			if _, err := users.Lock(ctx, ada.ID()); err != nil {
				return err
			}
			holdsUser()
			<-sessionLocked
			// The sign-out waits for the user by now, so it is the first
			// to find the cycle, and the one PostgreSQL refuses.
			time.Sleep(200 * time.Millisecond)
			return sessions.EndAllOfUser(ctx, ada.ID(), uuid.UUID{}, now)
		})
	}()
	<-userLocked
	attempts := 0
	err = sessions.UpdateByToken(ctx, token.Hash(refresh), func(ctx context.Context, found *session.Session, _ session.Presented) error {
		attempts++
		holdsSession()
		return events.Add(ctx, activity.NewEvent(ctx, found.UserID(), activity.SignedOut, now))
	})
	if err := errors.Join(err, <-changed); err != nil {
		t.Fatal(err)
	}
	if attempts != 2 {
		t.Fatalf("the sign-out ran %d times", attempts)
	}
}
