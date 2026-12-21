package webhook_test

import (
	"context"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

var now = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)

// hooks is a Store of webhooks in memory.
type hooks struct {
	held []*app.Webhook
	err  error
}

func (h hooks) ByID(_ context.Context, id uuid.UUID) (*app.Webhook, error) {
	if h.err != nil {
		return nil, h.err
	}
	for _, w := range h.held {
		if w.ID() == id {
			return w, nil
		}
	}
	return nil, app.ErrWebhookNotFound
}

func (h hooks) List(_ context.Context, appID uuid.UUID) ([]*app.Webhook, error) {
	var out []*app.Webhook
	for _, w := range h.held {
		if w.AppID() == appID {
			out = append(out, w)
		}
	}
	return out, h.err
}

// newHook returns a webhook of the app at url that takes types.
func newHook(t *testing.T, appID uuid.UUID, url string, types ...string) *app.Webhook {
	t.Helper()
	w, err := app.NewWebhook(uuid.NewV7(), appID, app.WebhookSpec{URL: url, EventTypes: types}, true, now)
	if err != nil {
		t.Fatal(err)
	}
	return w
}
