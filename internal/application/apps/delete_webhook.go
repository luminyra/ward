package apps

import (
	"context"
	"uuid"
)

// DeleteWebhook removes the webhook ID of the app AppID.
type DeleteWebhook struct{ AppID, ID uuid.UUID }

type deleteWebhook struct{ m *Manager }

func (h deleteWebhook) Handle(ctx context.Context, c DeleteWebhook) (struct{}, error) {
	return struct{}{}, h.m.Webhooks.Delete(ctx, c.AppID, c.ID)
}
