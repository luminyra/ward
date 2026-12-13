package query

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// GetAppQuery reads one app.
type GetAppQuery struct {
	AppID uuid.UUID
}

// GetAppHandler answers GetAppQuery.
type GetAppHandler struct{ apps ReadModel }

// NewGetAppHandler returns a GetAppHandler.
func NewGetAppHandler(apps ReadModel) *GetAppHandler { return &GetAppHandler{apps: apps} }

// Handle fails with app.ErrNotFound for an unknown app.
func (h *GetAppHandler) Handle(ctx context.Context, q GetAppQuery) (*app.App, error) {
	return h.apps.AppByID(ctx, q.AppID)
}
