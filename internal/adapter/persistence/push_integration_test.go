//go:build integration

package persistence_test

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/cask/casktest"
	"github.com/luminyra/ward/internal/adapter/persistence"
	"github.com/luminyra/ward/internal/adapter/persistence/migrations"
	"github.com/luminyra/ward/internal/domain/session"
)

// A session holds one token of a provider, a token belongs to one session of
// an app, and only open sessions' tokens are read.
func TestPushRepository(t *testing.T) {
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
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
	names := map[uuid.UUID]string{phone.ID(): "phone", laptop.ID(): "laptop", other.ID(): "other"}
	// reported lists the changes as session:providers, checking whose they are.
	reported := func(changed []session.PushChange, err error) []string {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, c := range changed {
			want := shop.ID()
			userID := ada.ID()
			if c.SessionID == other.ID() {
				want, userID = blog.ID(), cat.ID()
			}
			if c.AppID != want || c.UserID != userID || c.Providers == nil {
				t.Errorf("change %+v", c)
			}
			providers := make([]string, len(c.Providers))
			for i, p := range c.Providers {
				providers[i] = string(p)
			}
			got = append(got, names[c.SessionID]+":"+strings.Join(providers, "+"))
		}
		return got
	}
	told := func(got []string, want ...string) {
		t.Helper()
		if !slices.Equal(got, want) {
			t.Errorf("told of %v, want %v", got, want)
		}
	}
	put := func(s *session.Session, provider session.PushProvider, token string) []string {
		t.Helper()
		r := session.PushRegistration{SessionID: s.ID(), Provider: provider, Token: token, SetAt: now}
		return reported(repo.Put(ctx, s.AppID(), r))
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
			got = append(got, string(r.Provider)+"="+r.Token+"@"+names[r.SessionID])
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

	told(put(phone, session.FCM, "old"), "phone:fcm")
	told(put(phone, session.FCM, "t1"), "phone:fcm")
	told(put(phone, session.APNsVoIP, "v1"), "phone:apns_voip+fcm")
	told(put(other, session.FCM, "t1"), "other:fcm")
	// Registering what the session holds is no change.
	told(put(phone, session.FCM, "t1"))
	expect(ada.ID(), "apns_voip=v1@phone", "fcm=t1@phone")
	// The token moves to the laptop; the other app keeps its own.
	told(put(laptop, session.FCM, "t1"), "phone:apns_voip", "laptop:fcm")
	expect(ada.ID(), "apns_voip=v1@phone", "fcm=t1@laptop")
	expect(cat.ID(), "fcm=t1@other")
	told(reported(repo.Drop(ctx, shop.ID(), session.FCM, "t1", now)), "laptop:")
	told(reported(repo.Drop(ctx, shop.ID(), session.FCM, "t1", now)))
	expect(ada.ID(), "apns_voip=v1@phone")
	expect(cat.ID(), "fcm=t1@other")

	put(phone, session.FCM, "t2")
	told(reported(repo.Remove(ctx, phone.ID(), session.APNsVoIP, now)), "phone:fcm")
	told(reported(repo.Remove(ctx, phone.ID(), session.APNsVoIP, now)))
	expect(ada.ID(), "fcm=t2@phone")
	put(phone, session.WNS, "w1")
	told(reported(repo.Remove(ctx, phone.ID(), "", now)), "phone:")
	expect(ada.ID())

	// Those of an ended session are not read.
	put(phone, session.FCM, "t3")
	put(laptop, session.FCM, "t4")
	if _, err := sessions.End(ctx, ada.ID(), phone.ID(), now, session.Revoked); err != nil {
		t.Fatal(err)
	}
	expect(ada.ID(), "fcm=t4@laptop")
	// Taking a token from it, as a device signing in again does, tells only of
	// the session that got it.
	told(put(laptop, session.FCM, "t3"), "laptop:fcm")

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
					_, err := repo.Put(ctx, shop.ID(), session.PushRegistration{SessionID: s.ID(),
						Provider: session.APNs, Token: token, SetAt: now})
					return err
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
	db := casktest.Open(t, "WARD_TEST_DATABASE_URL", migrations.FS)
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
