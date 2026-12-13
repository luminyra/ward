package command

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// SetAllowedOriginsCommand replaces the browser origins of an app.
type SetAllowedOriginsCommand struct {
	AppID   uuid.UUID
	Origins []string
}

// SetAllowedOriginsHandler runs SetAllowedOriginsCommand.
type SetAllowedOriginsHandler struct {
	apps app.Repository
}

// NewSetAllowedOriginsHandler returns a SetAllowedOriginsHandler.
func NewSetAllowedOriginsHandler(apps app.Repository) *SetAllowedOriginsHandler {
	return &SetAllowedOriginsHandler{apps: apps}
}

// Handle fails with app.ErrNotFound for an unknown app, and reports
// invalid origins as a validation error.
func (h *SetAllowedOriginsHandler) Handle(ctx context.Context, cmd SetAllowedOriginsCommand) (*app.App, error) {
	var updated *app.App
	err := h.apps.Update(ctx, cmd.AppID, func(a *app.App) error {
		updated = a
		return a.SetAllowedOrigins(cmd.Origins)
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}
