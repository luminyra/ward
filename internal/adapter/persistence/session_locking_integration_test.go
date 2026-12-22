//go:build integration

package persistence_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask"
	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/seal"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/session"
)

// A sign-out records an event while it holds the session, and a change to
// the account ends the session while it holds the user. A change that locks
// the user lets the event in; deleting the user cannot, and the deadlock
// that follows is retried.
func TestSessionRepositoryUpdateByTokenAlongsideChangesToTheUser(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
	ctx := t.Context()
	shop := newApp(t, db)
	users, sessions := persistence.NewUserRepository(db), persistence.NewSessionRepository(db)
	events := persistence.NewEventRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	signedIn := func(userID uuid.UUID) (*session.Session, string) {
		t.Helper()
		s, refresh := session.Start(uuid.NewV7(), shop.ID(), userID, now, session.Policy{Idle: time.Hour, Lifetime: time.Hour})
		if err := sessions.Add(ctx, s); err != nil {
			t.Fatal(err)
		}
		return s, refresh
	}
	// signOut records a sign-out while change, which hold began by locking
	// the user, goes on to the session. It returns how each ended.
	signOut := func(refresh string, hold, change func(context.Context) error) (signedOut, changed error) {
		userLocked, sessionLocked, eventAdded := make(chan struct{}), make(chan struct{}), make(chan struct{})
		holdsUser := sync.OnceFunc(func() { close(userLocked) })
		holdsSession := sync.OnceFunc(func() { close(sessionLocked) })
		addedEvent := sync.OnceFunc(func() { close(eventAdded) })
		done := make(chan error, 1)
		go func() {
			done <- db.Tx(ctx, func(ctx context.Context) error {
				if err := hold(ctx); err != nil {
					return err
				}
				pid, err := backendPID(ctx, db)
				if err != nil {
					return err
				}
				holdsUser()
				<-sessionLocked
				// The sign-out reaches the event first, so that if the two
				// deadlock it is the first to find out, and the one
				// PostgreSQL refuses: it either waits for this transaction
				// or gets past the event.
				waitForLock(t, db, pid, eventAdded)
				return change(ctx)
			})
		}()
		<-userLocked
		signedOut = sessions.UpdateByToken(ctx, seal.HashOpaqueToken(refresh), func(ctx context.Context, found *session.Session, _ session.Presented) error {
			holdsSession()
			err := events.Add(ctx, activity.NewEvent(ctx, found.UserID(), activity.SignedOut, now))
			addedEvent()
			return err
		})
		return signedOut, <-done
	}

	// Another error of fn saves nothing.
	ada := newUser(t, db, shop.ID(), "ada@example.test").ID()
	s, refresh := signedIn(ada)
	broken := errors.New("broken")
	err := sessions.UpdateByToken(ctx, seal.HashOpaqueToken(refresh), func(_ context.Context, found *session.Session, _ session.Presented) error {
		found.End(now, session.Logout)
		return broken
	})
	if got, getErr := sessions.Get(ctx, s.ID()); !errors.Is(err, broken) || getErr != nil || got.EndedAt() != nil {
		t.Fatalf("got %v, %v", err, getErr)
	}

	// The sign-out does not wait for the lock, so there is no cycle.
	started := time.Now()
	signedOut, changed := signOut(refresh, func(ctx context.Context) error {
		_, err := users.Lock(ctx, ada)
		return err
	}, func(ctx context.Context) error {
		_, err := sessions.EndAllOfUser(ctx, ada, uuid.UUID{}, now, session.PasswordChanged)
		return err
	})
	if err := errors.Join(signedOut, changed); err != nil || time.Since(started) >= time.Second {
		t.Fatalf("after %v: %v", time.Since(started), err)
	}

	// Deleting does make one, and PostgreSQL refuses one of the two, usually
	// the sign-out, which is run again and finds the session gone. When it is
	// the deletion, that is run again after a sign-out that went through.
	bob := newUser(t, db, shop.ID(), "bob@example.test").ID()
	_, refresh = signedIn(bob)
	signedOut, changed = signOut(refresh, func(ctx context.Context) error {
		_, err := db.Exec(ctx, `SELECT 1 FROM users WHERE id = @id FOR UPDATE`, cask.Args{"id": bob})
		return err
	}, func(ctx context.Context) error { return users.Delete(ctx, bob) })
	if changed != nil || signedOut != nil && !errors.Is(signedOut, session.ErrInvalidToken) {
		t.Fatalf("sign-out: %v, delete: %v", signedOut, changed)
	}
}

// backendPID returns the PostgreSQL backend of ctx's transaction.
func backendPID(ctx context.Context, db *cask.DB) (int64, error) {
	return db.Get[int64](ctx, "SELECT pg_backend_pid()::bigint", cask.Args{})
}

// waitForLock waits until another backend waits for a lock that the backend
// pid holds, or until passed closes, the waiter having got by without
// waiting.
func waitForLock(t *testing.T, db *cask.DB, pid int64, passed <-chan struct{}) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		select {
		case <-passed:
			return
		default:
		}
		var waiting bool
		err := db.Pool().QueryRowContext(context.WithoutCancel(t.Context()),
			"SELECT EXISTS (SELECT 1 FROM pg_stat_activity WHERE $1::int = ANY (pg_blocking_pids(pid)))", pid).Scan(&waiting)
		if err != nil {
			t.Error(err)
			return
		}
		if waiting {
			return
		}
		if time.Now().After(deadline) {
			t.Error("no backend waited for the lock")
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
}
