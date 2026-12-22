package apps

import (
	"context"
	"uuid"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/app"
)

// DeleteApp removes the app ID with its sessions and keys, and its users
// unless another app shares them, for good. ConfirmName must be the app's
// name. The console's app stays, failing with app.ErrConsole.
type DeleteApp struct {
	ID          uuid.UUID
	ConfirmName string
}

type deleteApp struct{ m *Manager }

func (h deleteApp) Handle(ctx context.Context, c DeleteApp) (struct{}, error) {
	m := h.m
	if c.ID == m.Console {
		return struct{}{}, app.ErrConsole
	}
	keys, err := m.Reads.SecretKeysOfApp(ctx, c.ID)
	if err != nil {
		return struct{}{}, err
	}
	defer func() {
		m.Cache.ForgetApp(c.ID)
		m.Cache.ForgetOrigins()
		for _, k := range keys {
			m.Cache.ForgetSecretKey(k.Digest())
		}
	}()
	return struct{}{}, m.Apps.Delete(ctx, c.ID, func(a *app.App) error {
		return veto.Field("confirm_name", c.ConfirmName, veto.NewRule("NAME_MISMATCH", "must be the name of the app",
			func(name string) bool { return name == a.Name() }))
	})
}
