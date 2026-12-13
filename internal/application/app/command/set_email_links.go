package command

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// SetEmailLinksCommand sets the app pages that emails link to.
type SetEmailLinksCommand struct {
	AppID         uuid.UUID
	VerifyEmail   string
	ResetPassword string
}

// SetEmailLinksHandler runs SetEmailLinksCommand.
type SetEmailLinksHandler struct {
	apps app.Repository
}

// NewSetEmailLinksHandler returns a SetEmailLinksHandler.
func NewSetEmailLinksHandler(apps app.Repository) *SetEmailLinksHandler {
	return &SetEmailLinksHandler{apps: apps}
}

// Handle fails with app.ErrNotFound for an unknown app, and reports
// invalid links as a validation error.
func (h *SetEmailLinksHandler) Handle(ctx context.Context, cmd SetEmailLinksCommand) (*app.App, error) {
	var updated *app.App
	err := h.apps.Update(ctx, cmd.AppID, func(a *app.App) error {
		updated = a
		return a.SetEmailLinks(cmd.VerifyEmail, cmd.ResetPassword)
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}
