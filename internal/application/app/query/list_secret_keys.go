package query

import (
	"context"

	"github.com/luminyra/ward/internal/domain/app"
)

// ListSecretKeysQuery lists an app's keys, revoked ones included.
type ListSecretKeysQuery struct {
	AppID string
}

type ListSecretKeysHandler struct{ apps ReadModel }

func NewListSecretKeysHandler(apps ReadModel) *ListSecretKeysHandler {
	return &ListSecretKeysHandler{apps: apps}
}

func (h *ListSecretKeysHandler) Handle(ctx context.Context, q ListSecretKeysQuery) ([]*app.SecretKey, error) {
	a, err := byID(ctx, h.apps, q.AppID)
	if err != nil {
		return nil, err
	}
	return h.apps.SecretKeysOfApp(ctx, a.ID())
}
