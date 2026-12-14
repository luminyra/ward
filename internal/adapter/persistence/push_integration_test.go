//go:build integration

package persistence_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/dbtest"
	"github.com/luminyra/ward/internal/domain/session"
)

// A session holds one token of a provider, a token belongs to one session of
// an app, and only open sessions' tokens are read.
func TestPushRepository(t *testing.T) {
	db := dbtest.DB(t)
	ctx := t.Context()
	shop, blog := newApp(t, db), newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	cat := newUser(t, db, blog.ID(), "cat@example.test")
	sessions, repo := persistence.NewSessionRepository(db), persistence.NewPushRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	policy := session.Policy{Idle: time.Hour, Lifetime: 2 * time.Hour}
	start := func(appID, userID uuid.UUID, at time.Time) *session.Session {
		t.Helper()
		s, _ := session.Start(uuid.NewV7(), appID, userID, at, policy)
		if err := sessions.Add(ctx, s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	phone, laptop := start(shop.ID(), ada.ID(), now), start(shop.ID(), ada.ID(), now.Add(time.Second))
	other := start(blog.ID(), cat.ID(), now)
	put := func(s *session.Session, provider session.PushProvider, token string) {
		t.Helper()
		r := session.PushRegistration{SessionID: s.ID(), Provider: provider, Token: token, SetAt: now}
		if err := repo.Put(ctx, s.AppID(), r); err != nil {
			t.Fatal(err)
		}
	}
	// held lists the tokens of the user as provider=token@session.
	held := func(userID uuid.UUID) []string {
		t.Helper()
		found, err := repo.OfUser(ctx, userID, now)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, r := range found {
			name := map[uuid.UUID]string{phone.ID(): "phone", laptop.ID(): "laptop", other.ID(): "other"}[r.SessionID]
			got = append(got, string(r.Provider)+"="+r.Token+"@"+name)
			if !r.SetAt.Equal(now) {
				t.Errorf("set at %v", r.SetAt)
			}
		}
		return got
	}
	expect := func(userID uuid.UUID, want ...string) {
		t.Helper()
		if got := held(userID); !slices.Equal(got, want) {
			t.Fatalf("got %v, want %v", got, want)
		}
	}

	put(phone, session.FCM, "old")
	put(phone, session.FCM, "t1")
	put(phone, session.APNsVoIP, "v1")
	put(other, session.FCM, "t1")
	expect(ada.ID(), "apns_voip=v1@phone", "fcm=t1@phone")
	// The token moves to the laptop; the other app keeps its own.
	put(laptop, session.FCM, "t1")
	expect(ada.ID(), "apns_voip=v1@phone", "fcm=t1@laptop")
	expect(cat.ID(), "fcm=t1@other")
	if err := repo.Drop(ctx, shop.ID(), session.FCM, "t1"); err != nil {
		t.Fatal(err)
	}
	expect(ada.ID(), "apns_voip=v1@phone")
	expect(cat.ID(), "fcm=t1@other")

	put(phone, session.FCM, "t2")
	if err := repo.Remove(ctx, phone.ID(), session.APNsVoIP); err != nil {
		t.Fatal(err)
	}
	expect(ada.ID(), "fcm=t2@phone")
	put(phone, session.WNS, "w1")
	if err := repo.Remove(ctx, phone.ID(), ""); err != nil {
		t.Fatal(err)
	}
	expect(ada.ID())

	// Those of an ended session are not read.
	put(phone, session.FCM, "t3")
	put(laptop, session.FCM, "t4")
	if _, err := sessions.End(ctx, ada.ID(), phone.ID(), now, session.Revoked); err != nil {
		t.Fatal(err)
	}
	expect(ada.ID(), "fcm=t4@laptop")

	// Of sessions registering one token at once, one has it in the end.
	var racers []*session.Session
	for range 4 {
		racers = append(racers, start(shop.ID(), ada.ID(), now.Add(time.Minute)))
	}
	for i := range 20 {
		token := "shared-" + uuid.NewV7().String()
		var wg sync.WaitGroup
		for _, s := range racers {
			wg.Go(func() {
				err := db.Tx(ctx, func(ctx context.Context) error {
					return repo.Put(ctx, shop.ID(), session.PushRegistration{SessionID: s.ID(),
						Provider: session.APNs, Token: token, SetAt: now})
				})
				if err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		found, err := repo.OfUser(ctx, ada.ID(), now)
		if err != nil {
			t.Fatal(err)
		}
		holders := 0
		for _, r := range found {
			if r.Token == token {
				holders++
			}
		}
		if holders != 1 {
			t.Fatalf("round %d: %d sessions hold the token", i, holders)
		}
	}
}

// Deleting a user ends the sessions nobody has, so that each can be told of,
// and cleanup removes none that have not ended.
func TestSessionRepositoryEndingForDeletion(t *testing.T) {
	db := dbtest.DB(t)
	ctx := t.Context()
	shop := newApp(t, db)
	ada := newUser(t, db, shop.ID(), "ada@example.test")
	repo := persistence.NewSessionRepository(db)
	now := time.Now().UTC().Truncate(time.Microsecond)
	policy := session.Policy{Idle: time.Hour, Lifetime: 2 * time.Hour}
	start := func(at time.Time) *session.Session {
		t.Helper()
		s, _ := session.Start(uuid.NewV7(), shop.ID(), ada.ID(), at, policy)
		if err := repo.Add(ctx, s); err != nil {
			t.Fatal(err)
		}
		return s
	}
	// expired is past its lifetime and nobody has ended it.
	expired, open, gone := start(now.Add(-3*time.Hour)), start(now), start(now.Add(time.Second))
	if _, err := repo.End(ctx, ada.ID(), gone.ID(), now.Add(time.Second), session.Logout); err != nil {
		t.Fatal(err)
	}
	if n, err := repo.DeleteExpired(ctx, now.Add(2*time.Second)); err != nil || n != 0 {
		t.Fatalf("removed %d: %v", n, err)
	}
	ended, err := repo.EndAllOfDeleted(ctx, ada.ID(), now)
	if err != nil || len(ended) != 2 {
		t.Fatalf("ended %v, %v", ended, err)
	}
	if e := ended[0]; e.ID() != expired.ID() || e.EndReason() != session.Expired || !e.EndedAt().Equal(expired.TokenExpiresAt()) {
		t.Fatalf("expired: %q at %v", e.EndReason(), e.EndedAt())
	}
	if e := ended[1]; e.ID() != open.ID() || e.EndReason() != session.UserDeleted || !e.EndedAt().Equal(now) {
		t.Fatalf("open: %q at %v", e.EndReason(), e.EndedAt())
	}
}
