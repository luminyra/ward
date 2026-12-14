package webhook

import (
	"context"
	"encoding/json"
	"time"
	"uuid"

	"github.com/luminyra/dove"
	"github.com/luminyra/ward/api/event"
	"github.com/luminyra/ward/internal/application/accounts"
	"github.com/luminyra/ward/internal/domain/session"
	"github.com/luminyra/ward/pkg/clock"
)

// Pushes is a session.PushRepository that stages a
// session.push_tokens_changed webhook for every open session whose tokens
// change through it, in the transaction of the change. Like those of Users,
// the webhooks of one user arrive in the order they happened.
type Pushes struct {
	session.PushRepository
	tx        accounts.Transactor
	publisher dove.Publisher
	clock     clock.Clock
}

// NewPushes watches repo. tx runs the transactions repo joins, and publisher
// must stage in the transaction of the publishing context.
func NewPushes(repo session.PushRepository, tx accounts.Transactor, publisher dove.Publisher, clk clock.Clock) *Pushes {
	return &Pushes{PushRepository: repo, tx: tx, publisher: publisher, clock: clk}
}

func (r *Pushes) Put(ctx context.Context, appID uuid.UUID, p session.PushRegistration) ([]session.PushChange, error) {
	return r.telling(ctx, func(ctx context.Context) ([]session.PushChange, error) {
		return r.PushRepository.Put(ctx, appID, p)
	})
}

func (r *Pushes) Remove(ctx context.Context, sessionID uuid.UUID, provider session.PushProvider,
	now time.Time) ([]session.PushChange, error) {
	return r.telling(ctx, func(ctx context.Context) ([]session.PushChange, error) {
		return r.PushRepository.Remove(ctx, sessionID, provider, now)
	})
}

func (r *Pushes) Drop(ctx context.Context, appID uuid.UUID, provider session.PushProvider, token string,
	now time.Time) ([]session.PushChange, error) {
	return r.telling(ctx, func(ctx context.Context) ([]session.PushChange, error) {
		return r.PushRepository.Drop(ctx, appID, provider, token, now)
	})
}

// telling runs change and stages the webhooks of the sessions it changed, in
// one publication so that the queue locks are taken in one order.
func (r *Pushes) telling(ctx context.Context,
	change func(context.Context) ([]session.PushChange, error)) ([]session.PushChange, error) {
	var changed []session.PushChange
	err := r.tx.Tx(ctx, func(ctx context.Context) error {
		var err error
		if changed, err = change(ctx); err != nil || len(changed) == 0 {
			return err
		}
		msgs := make([]dove.Message, len(changed))
		for i, c := range changed {
			providers := make([]string, len(c.Providers))
			for j, p := range c.Providers {
				providers[j] = string(p)
			}
			body, err := json.Marshal(event.Message[event.PushTokensData]{
				Type: event.SessionPushTokensChanged, Timestamp: r.clock.Now().UTC(),
				Data: event.PushTokensData{
					AppID: c.AppID.String(), UserID: c.UserID.String(), SessionID: c.SessionID.String(), Providers: providers,
				},
			})
			if err != nil {
				return err
			}
			msgs[i] = dove.Message{
				Topic: Topic, Key: c.UserID.String(), Payload: body,
				Headers: map[string]string{appHeader: c.AppID.String(), typeHeader: string(event.SessionPushTokensChanged)},
			}
		}
		return r.publisher.Publish(ctx, msgs...)
	})
	if err != nil {
		return nil, err
	}
	return changed, nil
}
