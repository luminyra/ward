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
		if found.EndedAt() == nil || found.EndReason() != session.TokenReused {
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
	if _, err := repo.EndAllOfUser(ctx, ada.ID(), uuid.UUID{}, now, session.PasswordReset); err != nil {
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

// Sessions keep their device and push target, and lose the target when they
// end; a token belongs to one session at a time.
func TestSessionRepositoryDevicesAndPush(t *testing.T) {
	db := dbtest.DB(t)
	ctx := t.Context()
	shop, blog := newApp(t, db), newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	cat := newUser(t, db, blog.ID(), "cat@example.test")
	repo := persistence.NewSessionRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	policy := session.Policy{Idle: time.Hour, Lifetime: 2 * time.Hour}
	start := func(appID, userID uuid.UUID, d session.Device, at time.Time) *session.Session {
		t.Helper()
		s, _ := session.Start(uuid.NewV7(), appID, userID, at, policy)
		s.SetDevice(d)
		if err := repo.Add(ctx, s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	device := session.Device{ID: "d-1", Platform: session.Android, Name: "Pixel", Model: "Pixel 9", AppVersion: "3.1"}
	phone := start(shop.ID(), ada.ID(), device, now)
	laptop := start(shop.ID(), ada.ID(), session.Device{}, now)
	other := start(blog.ID(), cat.ID(), session.Device{}, now)
	fcm := session.PushTarget{Provider: session.FCM, Token: "registration"}
	setPush := func(id uuid.UUID, p session.PushTarget) {
		t.Helper()
		if err := repo.Update(ctx, id, func(_ context.Context, s *session.Session) error {
			s.SetPush(p, now)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	setPush(phone.ID(), fcm)
	setPush(other.ID(), fcm)
	got, err := repo.Get(ctx, phone.ID())
	if err != nil || got.Device() != device || got.Push() != fcm || !got.PushSetAt().Equal(now) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if err := repo.Update(ctx, uuid.NewV7(), func(context.Context, *session.Session) error { return nil }); !errors.Is(err, session.ErrNotFound) {
		t.Fatalf("an unknown session: %v", err)
	}
	boom := errors.New("boom")
	if err := repo.Update(ctx, phone.ID(), func(_ context.Context, s *session.Session) error {
		s.SetPush(session.PushTarget{}, now)
		return boom
	}); !errors.Is(err, boom) {
		t.Fatalf("got %v", err)
	}
	// The token moves to the laptop; the other app's session keeps its own.
	if err := repo.DropPushToken(ctx, shop.ID(), fcm, laptop.ID()); err != nil {
		t.Fatal(err)
	}
	setPush(laptop.ID(), fcm)
	for id, want := range map[uuid.UUID]session.PushTarget{phone.ID(): {}, laptop.ID(): fcm, other.ID(): fcm} {
		if got, err := repo.Get(ctx, id); err != nil || got.Push() != want {
			t.Errorf("%v holds %+v, want %+v: %v", id, got.Push(), want, err)
		}
	}
	// Ending clears the target, and an ended session comes back with its
	// reason.
	ended, err := repo.End(ctx, ada.ID(), laptop.ID(), now, session.Revoked)
	if err != nil || !ended.Push().IsZero() {
		t.Fatalf("end: %+v, %v", ended, err)
	}
	if got, err := repo.Get(ctx, laptop.ID()); err != nil || got.EndReason() != session.Revoked || !got.Push().IsZero() || !got.EndedAt().Equal(now) {
		t.Fatalf("got %+v, %v", got, err)
	}

	// Housekeeping ends sessions whose refresh token expired, at its
	// expiry, a batch at a time.
	later := now.Add(policy.Idle)
	old := start(shop.ID(), ada.ID(), session.Device{}, now.Add(-time.Minute))
	setPush(old.ID(), session.PushTarget{Provider: session.WNS, Token: "https://x.notify.windows.com/?t"})
	first, err := repo.EndExpired(ctx, later, 2)
	if err != nil || len(first) != 2 || first[0].ID() != old.ID() || !first[0].EndedAt().Equal(old.TokenExpiresAt()) ||
		first[0].EndReason() != session.Expired || !first[0].Push().IsZero() {
		t.Fatalf("first batch: %v, %v", first, err)
	}
	rest, err := repo.EndExpired(ctx, later, 2)
	if err != nil || len(rest) != 1 {
		t.Fatalf("second batch: %v, %v", rest, err)
	}
	if none, err := repo.EndExpired(ctx, later, 2); err != nil || len(none) != 0 {
		t.Fatalf("third batch: %v, %v", none, err)
	}
}
