package appcache

import (
	"context"
	"errors"
	"testing"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
)

type iconSource struct {
	app.IconRepository
	reads int
}

func (s *iconSource) Image(_ context.Context, _ uuid.UUID, digest string, size int) ([]byte, error) {
	s.reads++
	if digest == "gone" {
		return nil, app.ErrNoIcon
	}
	return make([]byte, size), nil
}

func TestIcons(t *testing.T) {
	source := &iconSource{}
	icons, err := NewIcons(source)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = icons.Close() }()
	id := uuid.NewV7()
	for range 3 {
		for _, size := range app.IconSizes {
			if image, err := icons.Image(t.Context(), id, "a", size); err != nil || len(image) != size {
				t.Fatalf("%d bytes, %v", len(image), err)
			}
		}
	}
	if source.reads != 3 || icons.Len() != 3 || icons.Cost() != 64+128+256 || icons.Stats().Hits != 6 {
		t.Fatalf("%d reads, %d images of %d bytes, %+v", source.reads, icons.Len(), icons.Cost(), icons.Stats())
	}
	// What is not there may be the next moment.
	for range 2 {
		if _, err := icons.Image(t.Context(), id, "gone", 64); !errors.Is(err, app.ErrNoIcon) {
			t.Fatalf("got %v", err)
		}
	}
	if source.reads != 5 {
		t.Fatalf("%d reads", source.reads)
	}
	// Stored does not go by what is kept.
	if _, err := icons.Stored(t.Context(), id, "a", 64); err != nil || source.reads != 6 {
		t.Fatalf("%d reads, %v", source.reads, err)
	}
}
