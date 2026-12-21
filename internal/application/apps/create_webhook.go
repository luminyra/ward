package apps

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// CreateWebhook subscribes the endpoint of Spec to the events of the app
// AppID. It is sent nothing unless Enabled.
type CreateWebhook struct {
	AppID   uuid.UUID
	Spec    app.WebhookSpec
	Enabled bool
}

type createWebhook struct{ m *Manager }

func (h createWebhook) Handle(ctx context.Context, c CreateWebhook) (*app.Webhook, error) {
	w, err := app.NewWebhook(uuid.NewV7(), c.AppID, c.Spec, c.Enabled, h.m.Clock.Now())
	if err != nil {
		return nil, err
	}
	if err := h.m.Webhooks.Add(ctx, w); err != nil {
		return nil, err
	}
	return w, nil
}
