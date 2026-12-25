package apps

import (
	"context"
	"uuid"

	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/page"
)

// IconMaker turns an image file into an icon, and reports a file that it
// cannot take as a validation error.
type IconMaker interface {
	Make(ctx context.Context, file []byte) (app.Icon, error)
}

// SetIcon gives the app ID the icon that Image, a file, makes.
type SetIcon struct {
	ID    uuid.UUID
	Image []byte
	// By is the user who does it, or zero for the holder of the admin token.
	By uuid.UUID
}

type setIcon struct{ m *Manager }

func (h setIcon) Handle(ctx context.Context, c SetIcon) (*app.App, error) {
	// Ahead of the transaction, which it would hold open.
	icon, err := h.m.IconMaker.Make(ctx, c.Image)
	if err != nil {
		return nil, err
	}
	return h.m.changeIcon(ctx, c.ID, c.By, app.IconSet, icon.Digest(), func(ctx context.Context) error {
		return h.m.Icons.Put(ctx, c.ID, icon)
	})
}

// RemoveIcon takes the icon of the app ID away.
type RemoveIcon struct {
	ID uuid.UUID
	By uuid.UUID
}

type removeIcon struct{ m *Manager }

func (h removeIcon) Handle(ctx context.Context, c RemoveIcon) (*app.App, error) {
	return h.m.changeIcon(ctx, c.ID, c.By, app.IconRemoved, "", func(ctx context.Context) error {
		return h.m.Icons.Delete(ctx, c.ID)
	})
}

// changeIcon stores the digest with the app, its images as store does, and
// the event, in one transaction. What changes nothing, such as to remove an
// icon that is not there, is no event.
func (m *Manager) changeIcon(ctx context.Context, id, by uuid.UUID, kind app.EventKind, digest string, store func(context.Context) error) (*app.App, error) {
	defer m.Cache.ForgetApp(id)
	var updated *app.App
	var same bool
	err := m.Tx.Tx(ctx, func(ctx context.Context) error {
		// First, as it locks the app: two changes at once apply one after
		// another.
		if err := m.Apps.Update(ctx, id, func(a *app.App) error {
			same = a.Icon() == digest
			a.SetIcon(digest)
			updated = a
			return nil
		}); err != nil {
			return err
		}
		if same {
			return nil
		}
		if err := store(ctx); err != nil {
			return err
		}
		return m.Events.Add(ctx, &app.Event{
			ID: uuid.NewV7(), AppID: id, Kind: kind, UserID: by, At: m.Clock.Now(), Client: activity.ClientFrom(ctx),
		})
	})
	if err != nil {
		return nil, err
	}
	return updated, nil
}

// SetIcon gives the app the icon that an image file makes, in place of the
// one it had. by is the user who does it, or zero for the holder of the admin
// token. It fails with app.ErrNotFound for an unknown app, and reports a file
// that makes no icon as a validation error.
func (m *Manager) SetIcon(ctx context.Context, id uuid.UUID, image []byte, by uuid.UUID) (*app.App, error) {
	return m.commands().setIcon.Handle(ctx, SetIcon{ID: id, Image: image, By: by})
}

// RemoveIcon takes the app's icon away, if it has one. It fails with
// app.ErrNotFound for an unknown app.
func (m *Manager) RemoveIcon(ctx context.Context, id, by uuid.UUID) (*app.App, error) {
	return m.commands().removeIcon.Handle(ctx, RemoveIcon{ID: id, By: by})
}

// History returns a page of what operators did to the app, newest first, and
// the before of the next one, which is zero on the last. It fails with
// app.ErrNotFound for an unknown app.
func (m *Manager) History(ctx context.Context, id, before uuid.UUID, size int) ([]*app.Event, uuid.UUID, error) {
	if _, err := m.Reads.AppByID(ctx, id); err != nil {
		return nil, uuid.UUID{}, err
	}
	return page.Fetch(size, func(e *app.Event) uuid.UUID { return e.ID }, func(limit int) ([]*app.Event, error) {
		return m.Events.ListOfApp(ctx, id, activity.Page{Before: before, Limit: limit})
	})
}
