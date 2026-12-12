package command

import (
	"context"

	"github.com/luminyra/ward/internal/domain/app"
)

// SetEmailLinksCommand sets the app pages that emails link to.
type SetEmailLinksCommand struct {
	AppID         string
	VerifyEmail   string
	ResetPassword string
}

type SetEmailLinksHandler struct {
	apps app.Repository
}

func NewSetEmailLinksHandler(apps app.Repository) *SetEmailLinksHandler {
	return &SetEmailLinksHandler{apps: apps}
}

func (h *SetEmailLinksHandler) Handle(ctx context.Context, cmd SetEmailLinksCommand) (*app.App, error) {
	id, err := app.ParseID(cmd.AppID)
	if err != nil {
		return nil, err
	}
	var updated *app.App
	err = h.apps.Update(ctx, id, func(a *app.App) error {
		updated = a
		return a.SetEmailLinks(cmd.VerifyEmail, cmd.ResetPassword)
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}
