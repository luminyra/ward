// Package command holds the state-changing use cases for apps.
package command

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/pkg/clock"
)

// CreateAppCommand creates an app with no allowed origins and no keys.
type CreateAppCommand struct {
	Name string
}

type CreateAppHandler struct {
	apps  app.Repository
	clock clock.Clock
}

func NewCreateAppHandler(apps app.Repository, clock clock.Clock) *CreateAppHandler {
	return &CreateAppHandler{apps: apps, clock: clock}
}

func (h *CreateAppHandler) Handle(ctx context.Context, cmd CreateAppCommand) (*app.App, error) {
	a, err := app.New(uuid.NewV7(), cmd.Name, h.clock.Now())
	if err != nil {
		return nil, err
	}
	if err := h.apps.Add(ctx, a); err != nil {
		return nil, err
	}
	return a, nil
}
