package changes_test

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/event"
	"github.com/luminyra/ward/internal/adapter/changes"
	"github.com/luminyra/ward/internal/adapter/webhook"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/clock"
)

// pushStore answers every change with what it holds.
type pushStore struct {
	session.PushRepository
	changed []session.PushChange
	err     error
}

func (s pushStore) Put(context.Context, uuid.UUID, session.PushRegistration) ([]session.PushChange, error) {
	return s.changed, s.err
}

func (s pushStore) Remove(context.Context, uuid.UUID, session.PushProvider, time.Time) ([]session.PushChange, error) {
	return s.changed, s.err
}

func (s pushStore) Drop(context.Context, uuid.UUID, session.PushProvider, string, time.Time) ([]session.PushChange, error) {
	return s.changed, s.err
}

// calls makes each kind of change through repo.
func calls(repo session.PushRepository) map[string]func() ([]session.PushChange, error) {
	ctx := context.Background()
	return map[string]func() ([]session.PushChange, error){
		"put": func() ([]session.PushChange, error) { return repo.Put(ctx, uuid.UUID{}, session.PushRegistration{}) },
		"remove": func() ([]session.PushChange, error) {
			return repo.Remove(ctx, uuid.UUID{}, "", now)
		},
		"drop": func() ([]session.PushChange, error) { return repo.Drop(ctx, uuid.UUID{}, session.FCM, "t", now) },
	}
}

func TestPushesTellOfEveryChange(t *testing.T) {
	phone := session.PushChange{AppID: uuid.NewV7(), UserID: uuid.NewV7(), SessionID: uuid.NewV7(),
		Providers: []session.PushProvider{session.APNs, session.APNsVoIP}}
	laptop := session.PushChange{AppID: phone.AppID, UserID: uuid.NewV7(), SessionID: uuid.NewV7(), Providers: []session.PushProvider{}}
	for name := range calls(nil) {
		outbox := &sessionStore{}
		call := calls(changes.NewPushes(pushStore{changed: []session.PushChange{phone, laptop}}, unitOf(outbox, outbox, nil), clock.Fixed(now)))[name]
		changed, err := call()
		if err != nil || len(changed) != 2 || len(outbox.staged) != 2 || outbox.calls != 1 {
			t.Fatalf("%s: %d told in %d publications, %v", name, len(outbox.staged), outbox.calls, err)
		}
		for i, want := range []session.PushChange{phone, laptop} {
			msg := outbox.staged[i]
			var told event.Message[event.PushTokensData]
			if err := json.Unmarshal(msg.Payload, &told); err != nil {
				t.Fatal(err)
			}
			providers := []string{"apns", "apns_voip"}[:len(want.Providers)]
			if told.Type != "session.push_tokens_changed" || !told.Timestamp.Equal(now) || msg.Key != want.UserID.String() ||
				msg.Topic != webhook.Topic || told.Data.AppID != want.AppID.String() || told.Data.UserID != want.UserID.String() ||
				told.Data.SessionID != want.SessionID.String() || told.Data.Providers == nil || !slices.Equal(told.Data.Providers, providers) {
				t.Errorf("%s: %s", name, msg.Payload)
			}
		}
	}
}

func TestPushesTellNothingWithoutAChange(t *testing.T) {
	boom := errors.New("boom")
	one := []session.PushChange{{AppID: uuid.NewV7(), UserID: uuid.NewV7(), SessionID: uuid.NewV7()}}
	for name := range calls(nil) {
		for what, test := range map[string]struct {
			store   pushStore
			publish error
		}{
			"nothing changed":    {store: pushStore{}},
			"the change failed":  {store: pushStore{changed: one, err: boom}},
			"the outbox is down": {store: pushStore{changed: one}, publish: boom},
		} {
			outbox := &sessionStore{publish: test.publish}
			_, err := calls(changes.NewPushes(test.store, unitOf(outbox, outbox, nil), clock.Fixed(now)))[name]()
			want := test.store.err
			if want == nil {
				want = test.publish
			}
			if !errors.Is(err, want) || len(outbox.staged) != 0 {
				t.Errorf("%s, %s: %v, %d staged", name, what, err, len(outbox.staged))
			}
		}
	}
}
