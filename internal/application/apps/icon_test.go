package apps_test

import (
	"context"
	"errors"
	"slices"
	"testing"
	"uuid"

	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/pkg/clock"
)

// maker makes an icon of the bytes of a file, unless there are none.
type maker struct{ inTx *bool }

var errNoImage = errors.New("not an image")

func (m maker) Make(_ context.Context, file []byte) (app.Icon, error) {
	if *m.inTx {
		return app.Icon{}, errors.New("made while a transaction is open")
	}
	if len(file) == 0 {
		return app.Icon{}, errNoImage
	}
	return app.NewIcon(map[int][]byte{64: file, 128: file, 256: file}), nil
}

// iconStore keeps icons and events, which must change in a transaction.
type iconStore struct {
	icons  map[uuid.UUID]app.Icon
	events []*app.Event
	page   activity.Page
	inTx   bool
	err    error
}

func (s *iconStore) Tx(ctx context.Context, fn func(context.Context) error) error {
	s.inTx = true
	defer func() { s.inTx = false }()
	return fn(ctx)
}

func (s *iconStore) write() error {
	if !s.inTx {
		return errors.New("written outside a transaction")
	}
	return s.err
}

func (s *iconStore) Put(_ context.Context, id uuid.UUID, icon app.Icon) error {
	s.icons[id] = icon
	return s.write()
}

func (s *iconStore) Delete(_ context.Context, id uuid.UUID) error {
	delete(s.icons, id)
	return s.write()
}

type eventStore struct {
	app.EventRepository
	*iconStore
}

func (s eventStore) Add(_ context.Context, e *app.Event) error {
	s.events = append(s.events, e)
	return s.write()
}

func (s eventStore) ListOfApp(_ context.Context, _ uuid.UUID, page activity.Page) ([]*app.Event, error) {
	s.page = page
	return s.events[:min(len(s.events), page.Limit)], s.err
}

func (s *iconStore) Image(context.Context, uuid.UUID, string, int) ([]byte, error) {
	return nil, app.ErrNoIcon
}

func TestIcons(t *testing.T) {
	s, held, c := newStore(), &iconStore{icons: map[uuid.UUID]app.Icon{}}, &cache{}
	m := &apps.Manager{
		Apps: s, Reads: appReads{store: s}, Cache: c, Clock: clock.Fixed(now),
		IconMaker: maker{&held.inTx}, Icons: held, Events: eventStore{iconStore: held}, Tx: held,
	}
	a, err := m.Create(t.Context(), apps.NewApp{Name: "Shop"})
	if err != nil {
		t.Fatal(err)
	}
	id, by := a.ID(), uuid.NewV7()
	c.forgot()
	from := activity.Client{IP: "203.0.113.7", UserAgent: "test"}
	ctx := activity.WithClient(t.Context(), from)

	got, err := m.SetIcon(ctx, id, []byte("one"), by)
	if err != nil || got.Icon() == "" || got.Icon() != held.icons[id].Digest() {
		t.Fatalf("set: %v", err)
	}
	if e := held.events[0]; e.AppID != id || e.Kind != app.IconSet || e.UserID != by || !e.At.Equal(now) || e.Client != from || e.ID == (uuid.UUID{}) {
		t.Fatalf("recorded %+v", e)
	}
	if !slices.Equal(c.forgot(), []string{"app " + id.String()}) {
		t.Fatal("the cache still has the app without its icon")
	}
	if _, err := m.SetIcon(ctx, id, nil, by); !errors.Is(err, errNoImage) || len(held.events) != 1 {
		t.Fatalf("not an image: %v", err)
	}
	got, err = m.RemoveIcon(ctx, id, uuid.UUID{})
	if err != nil || got.Icon() != "" || len(held.icons) != 0 {
		t.Fatalf("remove: %v", err)
	}
	if e := held.events[1]; e.Kind != app.IconRemoved || e.UserID != (uuid.UUID{}) {
		t.Fatalf("recorded %+v", e)
	}

	// Nothing changes, and nothing is recorded.
	if got, err = m.RemoveIcon(ctx, id, by); err != nil || got.Icon() != "" || len(held.events) != 2 {
		t.Fatalf("remove what is not there: %v, %d events", err, len(held.events))
	}

	events, next, err := m.History(ctx, id, by, 1)
	if err != nil || len(events) != 1 || next != events[0].ID || held.page != (activity.Page{Before: by, Limit: 2}) {
		t.Fatalf("history: %v, %v of %+v", events, err, held.page)
	}
	other := uuid.NewV7()
	_, setErr := m.SetIcon(ctx, other, []byte("one"), by)
	_, removeErr := m.RemoveIcon(ctx, other, by)
	_, _, historyErr := m.History(ctx, other, uuid.UUID{}, 0)
	if !errors.Is(setErr, app.ErrNotFound) || !errors.Is(removeErr, app.ErrNotFound) || !errors.Is(historyErr, app.ErrNotFound) || len(held.icons) != 0 {
		t.Fatalf("an unknown app: %v, %v, %v", setErr, removeErr, historyErr)
	}
	held.err = errors.New("database down")
	_, setErr = m.SetIcon(ctx, id, []byte("two"), by)
	_, removeErr = m.RemoveIcon(ctx, id, by)
	if !errors.Is(setErr, held.err) || !errors.Is(removeErr, held.err) {
		t.Fatalf("got %v, %v", setErr, removeErr)
	}
}
