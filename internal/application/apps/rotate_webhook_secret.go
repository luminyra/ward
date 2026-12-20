package apps

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// RotateWebhookSecret gives the webhook ID of the app AppID a new secret;
// the old one still signs for app.RotationOverlap.
type RotateWebhookSecret struct{ AppID, ID uuid.UUID }

// RotatedSecret is the webhook whose secret was rotated, and the only copy
// of its new secret.
type RotatedSecret struct {
	Webhook *app.Webhook
	Secret  string
}

type rotateWebhookSecret struct{ m *Manager }

func (h rotateWebhookSecret) Handle(ctx context.Context, c RotateWebhookSecret) (RotatedSecret, error) {
	var rotated RotatedSecret
	err := h.m.Webhooks.Update(ctx, c.AppID, c.ID, func(w *app.Webhook) error {
		rotated = RotatedSecret{Webhook: w, Secret: w.RotateSecret(h.m.Clock.Now())}
		return nil
	})
	if err != nil {
		return RotatedSecret{}, err
	}
	return rotated, nil
}
