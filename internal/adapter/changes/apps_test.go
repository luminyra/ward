package changes_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/event"
	"github.com/luminyra/ward/internal/adapter/changes"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/clock"
)

// appStore deletes apps, and is the transaction and outbox around that.
type appStore struct {
	app.Repository
	deleted []uuid.UUID
	staged  []dove.Message
	fail    error
}

func (s *appStore) Tx(ctx context.Context, fn func(context.Context) error) error { return fn(ctx) }

func (s *appStore) Publish(_ context.Context, msgs ...dove.Message) error {
	if len(s.deleted) == 0 {
		return errors.New("staged before the app was deleted")
	}
	s.staged = append(s.staged, msgs...)
	return nil
}

func (s *appStore) Delete(_ context.Context, id uuid.UUID, _ func(*app.App) error) error {
	if s.fail != nil {
		return s.fail
	}
	s.deleted = append(s.deleted, id)
	return nil
}

func TestADeletedAppIsTold(t *testing.T) {
	s, id := &appStore{fail: app.ErrNotFound}, uuid.NewV7()
	repo := changes.NewApps(s, unitOf(s, s, nil), clock.Fixed(now))
	if err := repo.Delete(t.Context(), id, nil); !errors.Is(err, app.ErrNotFound) || len(s.staged) != 0 {
		t.Fatalf("failed delete: %v, staged %v", err, s.staged)
	}
	s.fail = nil
	if err := repo.Delete(t.Context(), id, nil); err != nil || len(s.staged) != 1 {
		t.Fatalf("delete: %v, staged %v", err, s.staged)
	}
	m := s.staged[0]
	var body event.Message[event.AppData]
	if err := json.Unmarshal(m.Payload, &body); err != nil || body.Type != event.AppDeleted || body.Data.AppID != id.String() || !body.Timestamp.Equal(now) {
		t.Errorf("body %s, %v", m.Payload, err)
	}
	if m.Key != id.String() || m.Headers["ward-app-id"] != id.String() || m.Headers["ward-event-type"] != "app.deleted" {
		t.Errorf("message %+v", m)
	}
}
