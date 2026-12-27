package apps

import (
	"context"
	"errors"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

// CreateApp adds App with no allowed origins and no keys.
type CreateApp struct{ App NewApp }

type createApp struct{ m *Manager }

func (h createApp) Handle(ctx context.Context, c CreateApp) (*app.App, error) {
	m, n := h.m, c.App
	a, err := app.New(uuid.NewV7(), n.Name, m.Clock.Now())
	if err != nil {
		return nil, err
	}
	if n.CloseSignUp {
		if err := a.SetSignUp(nil); err != nil {
			return nil, err
		}
	}
	if n.ShareUsersWith != "" {
		other, err := m.pool(ctx, n.ShareUsersWith)
		if err != nil {
			return nil, err
		}
		a.JoinPool(other)
	}
	defer m.Cache.ForgetApp(a.ID())
	if err := m.Apps.Add(ctx, a); err != nil {
		// The pool can go between the look above and the adding.
		if n.ShareUsersWith != "" && errors.Is(err, app.ErrNotFound) {
			return nil, noAppToShare(n.ShareUsersWith)
		}
		return nil, err
	}
	return a, nil
}
