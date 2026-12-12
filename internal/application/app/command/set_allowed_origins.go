package command

import (
	"context"

	"github.com/luminyra/ward/internal/domain/app"
)

// SetAllowedOriginsCommand replaces the browser origins of an app.
type SetAllowedOriginsCommand struct {
	AppID   string
	Origins []string
}

type SetAllowedOriginsHandler struct {
	apps app.Repository
}

func NewSetAllowedOriginsHandler(apps app.Repository) *SetAllowedOriginsHandler {
	return &SetAllowedOriginsHandler{apps: apps}
}

func (h *SetAllowedOriginsHandler) Handle(ctx context.Context, cmd SetAllowedOriginsCommand) (*app.App, error) {
	id, err := app.ParseID(cmd.AppID)
	if err != nil {
		return nil, err
	}
	var updated *app.App
	err = h.apps.Update(ctx, id, func(a *app.App) error {
		updated = a
		return a.SetAllowedOrigins(cmd.Origins)
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}
