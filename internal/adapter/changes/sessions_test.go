package changes_test

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/internal/adapter/changes"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/clock"
)

// sessionStore holds sessions, and is the transaction and outbox around
// them. Its updates save even when fn reports session.ErrInvalidToken.
type sessionStore struct {
	session.Repository
	held   map[uuid.UUID]*session.Session
	staged []dove.Message
	// calls counts the publications, each of which locks its queues apart.
	calls   int
	fail    error
	publish error
}

func (s *sessionStore) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (s *sessionStore) Publish(_ context.Context, msgs ...dove.Message) error {
	if s.publish != nil {
		return s.publish
	}
	s.calls++
	s.staged = append(s.staged, msgs...)
	return nil
}

func (s *sessionStore) UpdateByToken(ctx context.Context, _ [sha256.Size]byte, fn func(context.Context, *session.Session, session.Presented) error) error {
	for _, found := range s.held {
		return fn(ctx, found, session.Presented{})
	}
	return session.ErrInvalidToken
}

func (s *sessionStore) Update(ctx context.Context, id uuid.UUID, fn func(context.Context, *session.Session) error) error {
	found, ok := s.held[id]
	if !ok {
		return session.ErrNotFound
	}
	return fn(ctx, found)
}

func (s *sessionStore) End(_ context.Context, userID, id uuid.UUID, now time.Time, reason session.EndReason) (*session.Session, error) {
	if s.fail != nil {
		return nil, s.fail
	}
	found, ok := s.held[id]
	if !ok || found.UserID() != userID || found.EndedAt() != nil {
		return nil, session.ErrNotFound
	}
	found.End(now, reason)
	return found, nil
}

func (s *sessionStore) ending(now time.Time, reason session.EndReason, which func(*session.Session) bool) ([]*session.Session, error) {
	if s.fail != nil {
		return nil, s.fail
	}
	var ended []*session.Session
	for _, found := range s.held {
		if found.EndedAt() == nil && which(found) {
			found.End(now, reason)
			ended = append(ended, found)
		}
	}
	return ended, nil
}

func (s *sessionStore) EndAllOfUser(_ context.Context, userID, keep uuid.UUID, now time.Time, reason session.EndReason) ([]*session.Session, error) {
	return s.ending(now, reason, func(found *session.Session) bool { return found.UserID() == userID && found.ID() != keep })
}

func (s *sessionStore) EndAllOfDeleted(ctx context.Context, userID uuid.UUID, now time.Time) ([]*session.Session, error) {
	return s.EndAllOfUser(ctx, userID, uuid.UUID{}, now, session.UserDeleted)
}

func (s *sessionStore) EndExpired(_ context.Context, now time.Time, _ int) ([]*session.Session, error) {
	return s.ending(now, session.Expired, func(found *session.Session) bool { return !found.Open(now) })
}

func (s *sessionStore) add(userID uuid.UUID, d session.Device) *session.Session {
	started, _ := session.Start(uuid.NewV7(), uuid.NewV7(), userID, now, session.Policy{Idle: time.Hour, Lifetime: 2 * time.Hour})
	started.SetDevice(d)
	s.held[started.ID()] = started
	return started
}

type ended struct {
	Type      string
	Timestamp time.Time
	Data      struct {
		AppID, UserID, SessionID uuid.UUID
		Reason                   string
		EndTime                  time.Time
		Device                   struct{ DeviceID, Platform, Name, Model, AppVersion string }
	}
}

func TestSessionsTellOfEveryEnd(t *testing.T) {
	s := &sessionStore{held: map[uuid.UUID]*session.Session{}}
	sessions := changes.NewSessions(s, unitOf(s, s, nil), clock.Fixed(now))
	ctx := context.Background()
	ada := uuid.NewV7()
	phone := s.add(ada, session.Device{ID: "d-1", Platform: session.IOS, Name: "Ada's iPhone", Model: "iPhone16,2", AppVersion: "1.0"})

	if _, err := sessions.End(ctx, ada, phone.ID(), now, session.Revoked); err != nil {
		t.Fatal(err)
	}
	m := s.staged[0]
	var b ended
	if err := json.Unmarshal(m.Payload, &b); err != nil {
		t.Fatal(err)
	}
	if m.Topic != webhook.Topic || m.Key != ada.String() || m.Headers["ward-app-id"] != phone.AppID().String() ||
		b.Type != "session.ended" || !b.Timestamp.Equal(now) || b.Data.AppID != phone.AppID() || b.Data.UserID != ada ||
		b.Data.SessionID != phone.ID() || b.Data.Reason != "revoked" || !b.Data.EndTime.Equal(now) ||
		b.Data.Device.DeviceID != "d-1" || b.Data.Device.Platform != "ios" || b.Data.Device.Name != "Ada's iPhone" ||
		b.Data.Device.Model != "iPhone16,2" || b.Data.Device.AppVersion != "1.0" {
		t.Fatalf("%+v %+v", m, b)
	}
	if _, err := sessions.End(ctx, ada, phone.ID(), now, session.Revoked); !errors.Is(err, session.ErrNotFound) || len(s.staged) != 1 {
		t.Fatalf("ending twice: %v, %d staged", err, len(s.staged))
	}

	s.add(ada, session.Device{})
	s.add(ada, session.Device{})
	if all, err := sessions.EndAllOfUser(ctx, ada, uuid.UUID{}, now, session.PasswordChanged); err != nil || len(all) != 2 || len(s.staged) != 3 {
		t.Fatalf("end all: %v, %d staged", err, len(s.staged))
	}
	// A refresh that ends its session for reuse tells of it, though it fails.
	s.held = map[uuid.UUID]*session.Session{}
	reused := s.add(uuid.NewV7(), session.Device{})
	err := sessions.UpdateByToken(ctx, [sha256.Size]byte{}, func(_ context.Context, found *session.Session, _ session.Presented) error {
		found.End(now, session.TokenReused)
		return session.ErrTokenReused
	})
	if !errors.Is(err, session.ErrTokenReused) || len(s.staged) != 4 || !reasonIs(t, s.staged[3], "token_reused") {
		t.Fatalf("reuse: %v, %d staged", err, len(s.staged))
	}
	// An update that changes nothing else, or fails, tells nothing.
	if err := sessions.UpdateByToken(ctx, [sha256.Size]byte{}, func(context.Context, *session.Session, session.Presented) error { return nil }); err != nil {
		t.Fatal(err)
	}
	delete(s.held, reused.ID())
	other := s.add(uuid.NewV7(), session.Device{})
	boom := errors.New("boom")
	err = sessions.Update(ctx, other.ID(), func(_ context.Context, found *session.Session) error {
		found.End(now, session.Logout)
		return boom
	})
	if !errors.Is(err, boom) || len(s.staged) != 4 {
		t.Fatalf("a failed update: %v, %d staged", err, len(s.staged))
	}
	fresh := s.add(uuid.NewV7(), session.Device{})
	if err := sessions.Update(ctx, fresh.ID(), func(_ context.Context, found *session.Session) error {
		found.End(now, session.Logout)
		return nil
	}); err != nil || len(s.staged) != 5 {
		t.Fatalf("update: %v, %d staged", err, len(s.staged))
	}

	expired := s.add(uuid.NewV7(), session.Device{})
	later := now.Add(3 * time.Hour)
	if gone, err := sessions.EndExpired(ctx, later, 10); err != nil || !slices.Contains(gone, expired) || !reasonIs(t, s.staged[len(s.staged)-1], "expired") {
		t.Fatalf("expired: %v, %v", gone, err)
	}
}

// Ends told in one publication take the queue locks in one order.
func TestSessionsTellOfABatchAtOnce(t *testing.T) {
	s := &sessionStore{held: map[uuid.UUID]*session.Session{}}
	sessions := changes.NewSessions(s, unitOf(s, s, nil), clock.Fixed(now))
	ada := uuid.NewV7()
	s.add(ada, session.Device{})
	s.add(ada, session.Device{})
	ended, err := sessions.EndAllOfUser(t.Context(), ada, uuid.UUID{}, now, session.Revoked)
	if err != nil || len(ended) != 2 || len(s.staged) != 2 || s.calls != 1 {
		t.Fatalf("%d told in %d publications, %v", len(s.staged), s.calls, err)
	}
}

func TestSessionsTellNothingOfAFailedEnd(t *testing.T) {
	boom := errors.New("boom")
	s := &sessionStore{held: map[uuid.UUID]*session.Session{}, fail: boom}
	sessions := changes.NewSessions(s, unitOf(s, s, nil), clock.Fixed(now))
	ctx := context.Background()
	ada := uuid.NewV7()
	phone := s.add(ada, session.Device{})
	if _, err := sessions.End(ctx, ada, phone.ID(), now, session.Revoked); !errors.Is(err, boom) {
		t.Fatalf("end: %v", err)
	}
	if _, err := sessions.EndAllOfUser(ctx, ada, uuid.UUID{}, now, session.Revoked); !errors.Is(err, boom) {
		t.Fatalf("end all: %v", err)
	}
	s.fail, s.publish = nil, boom
	if _, err := sessions.End(ctx, ada, phone.ID(), now, session.Revoked); !errors.Is(err, boom) {
		t.Fatalf("end that cannot be told: %v", err)
	}
	s.add(ada, session.Device{})
	if _, err := sessions.EndAllOfUser(ctx, ada, uuid.UUID{}, now, session.Revoked); !errors.Is(err, boom) {
		t.Fatalf("end all that cannot be told: %v", err)
	}
	s.add(ada, session.Device{})
	err := sessions.Update(ctx, phone.ID(), func(_ context.Context, found *session.Session) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	fresh := s.add(ada, session.Device{})
	err = sessions.Update(ctx, fresh.ID(), func(_ context.Context, found *session.Session) error {
		found.End(now, session.Logout)
		return nil
	})
	if !errors.Is(err, boom) || len(s.staged) != 0 {
		t.Fatalf("update that cannot be told: %v, %d staged", err, len(s.staged))
	}
}

func reasonIs(t *testing.T, m dove.Message, reason string) bool {
	t.Helper()
	var b ended
	if err := json.Unmarshal(m.Payload, &b); err != nil {
		t.Fatal(err)
	}
	return b.Data.Reason == reason
}

func (s *sessionStore) EndSignOn(_ context.Context, userID, signOnID uuid.UUID, now time.Time, reason session.EndReason) ([]*session.Session, error) {
	return s.ending(now, reason, func(found *session.Session) bool {
		return found.UserID() == userID && (found.ID() == signOnID || found.SignOnID() == signOnID)
	})
}

// Apps hear of the sessions a sign-on started, and nothing of the sign-on.
func TestSessionsTellNothingOfSignOns(t *testing.T) {
	s := &sessionStore{held: map[uuid.UUID]*session.Session{}}
	sessions := changes.NewSessions(s, unitOf(s, s, nil), clock.Fixed(now))
	ada := uuid.NewV7()
	signOn, started := s.add(ada, session.Device{}), s.add(ada, session.Device{})
	signOn.MakeSignOn()
	started.StartFrom(signOn.ID())
	ended, err := sessions.EndSignOn(t.Context(), ada, signOn.ID(), now, session.Logout)
	if err != nil || len(ended) != 2 || len(s.staged) != 1 {
		t.Fatalf("%d told of %d ended, %v", len(s.staged), len(ended), err)
	}
	var b struct {
		Data struct {
			SessionID uuid.UUID `json:"sessionId"`
		} `json:"data"`
	}
	if err := json.Unmarshal(s.staged[0].Payload, &b); err != nil || b.Data.SessionID != started.ID() {
		t.Fatalf("told of %v, %v", b.Data.SessionID, err)
	}
}
