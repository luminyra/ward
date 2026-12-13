package query

import (
	"context"

	"github.com/luminyra/ward/internal/domain/app"
)

// ListAppsQuery lists every app, oldest first. An instance serves a handful
// of apps, so the list is not paginated.
type ListAppsQuery struct{}

// ListAppsHandler answers ListAppsQuery.
type ListAppsHandler struct{ apps ReadModel }

// NewListAppsHandler returns a ListAppsHandler.
func NewListAppsHandler(apps ReadModel) *ListAppsHandler { return &ListAppsHandler{apps: apps} }

// Handle returns every app, oldest first.
func (h *ListAppsHandler) Handle(ctx context.Context, _ ListAppsQuery) ([]*app.App, error) {
	return h.apps.AllApps(ctx)
}
