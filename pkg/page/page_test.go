package page

import (
	"errors"
	"testing"
	"uuid"
)

func TestFetch(t *testing.T) {
	ids := make([]uuid.UUID, 300)
	for i := range ids {
		ids[i] = uuid.NewV7()
	}
	self := func(id uuid.UUID) uuid.UUID { return id }
	for name, tc := range map[string]struct {
		size, held, want int
		more             bool
	}{
		"default":  {0, 300, DefaultSize, true},
		"capped":   {1000, 300, MaxSize, true},
		"the last": {10, 10, 10, false},
		"one over": {10, 11, 10, true},
		"empty":    {10, 0, 0, false},
	} {
		items, next, err := Fetch(tc.size, self, func(limit int) ([]uuid.UUID, error) { return ids[:min(limit, tc.held)], nil })
		if err != nil || len(items) != tc.want || (next != uuid.UUID{}) != tc.more || (tc.more && next != items[len(items)-1]) {
			t.Errorf("%s: %d items, next %v, %v", name, len(items), next, err)
		}
	}
	broken := errors.New("broken")
	if _, _, err := Fetch(1, self, func(int) ([]uuid.UUID, error) { return nil, broken }); !errors.Is(err, broken) {
		t.Fatalf("got %v", err)
	}
}
