package query

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// ListSecretKeysQuery lists an app's keys, revoked ones included.
type ListSecretKeysQuery struct {
	AppID uuid.UUID
}

// ListSecretKeysHandler answers ListSecretKeysQuery.
type ListSecretKeysHandler struct{ apps ReadModel }

// NewListSecretKeysHandler returns a ListSecretKeysHandler.
func NewListSecretKeysHandler(apps ReadModel) *ListSecretKeysHandler {
	return &ListSecretKeysHandler{apps: apps}
}

// Handle fails with app.ErrNotFound for an unknown app.
func (h *ListSecretKeysHandler) Handle(ctx context.Context, q ListSecretKeysQuery) ([]*app.SecretKey, error) {
	a, err := h.apps.AppByID(ctx, q.AppID)
	if err != nil {
		return nil, err
	}
	return h.apps.SecretKeysOfApp(ctx, a.ID())
}
