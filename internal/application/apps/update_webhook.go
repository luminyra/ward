package apps

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// UpdateWebhook applies Change to the webhook ID of the app AppID.
type UpdateWebhook struct {
	AppID, ID uuid.UUID
	Change    WebhookChange
}

type updateWebhook struct{ m *Manager }

func (h updateWebhook) Handle(ctx context.Context, c UpdateWebhook) (*app.Webhook, error) {
	change := c.Change
	var updated *app.Webhook
	err := h.m.Webhooks.Update(ctx, c.AppID, c.ID, func(w *app.Webhook) error {
		now, spec := h.m.Clock.Now(), w.Spec()
		if change.URL != nil {
			spec.URL = *change.URL
		}
		if change.EventTypes != nil {
			spec.EventTypes = *change.EventTypes
		}
		if change.Description != nil {
			spec.Description = *change.Description
		}
		if change.URL != nil || change.EventTypes != nil || change.Description != nil {
			if err := w.Update(spec, now); err != nil {
				return err
			}
		}
		if change.Disabled != nil {
			w.SetDisabled(*change.Disabled, now)
		}
		updated = w
		return nil
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}
