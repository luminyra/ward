package query

import (
	"context"

	"github.com/luminyra/ward/internal/domain/app"
)

type GetAppQuery struct {
	AppID string
}

type GetAppHandler struct{ apps ReadModel }

func NewGetAppHandler(apps ReadModel) *GetAppHandler { return &GetAppHandler{apps: apps} }

func (h *GetAppHandler) Handle(ctx context.Context, q GetAppQuery) (*app.App, error) {
	return byID(ctx, h.apps, q.AppID)
}
