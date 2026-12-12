package query

import (
	"context"

	"github.com/luminyra/ward/internal/domain/app"
)

// ListAppsQuery lists every app, oldest first. An instance serves a handful
// of apps, so the list is not paginated.
type ListAppsQuery struct{}

type ListAppsHandler struct{ apps ReadModel }

func NewListAppsHandler(apps ReadModel) *ListAppsHandler { return &ListAppsHandler{apps: apps} }

func (h *ListAppsHandler) Handle(ctx context.Context, _ ListAppsQuery) ([]*app.App, error) {
	return h.apps.AllApps(ctx)
}
