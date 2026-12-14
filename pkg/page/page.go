// Package page cuts a list that is read in order into pages.
package page

import "uuid"

// The size of a page when none is asked for, and the most there is.
const (
	DefaultSize = 50
	MaxSize     = 200
)

// Fetch returns a page of up to size items, DefaultSize when size is not
// positive and never more than MaxSize, and the ID to continue after, which
// is zero on the last page. fetch returns at most limit items from where
// the page begins.
func Fetch[T any](size int, id func(T) uuid.UUID, fetch func(limit int) ([]T, error)) ([]T, uuid.UUID, error) {
	if size <= 0 {
		size = DefaultSize
	}
	size = min(size, MaxSize)
	// One more than asked for tells whether there is a next page.
	items, err := fetch(size + 1)
	if err != nil {
		return nil, uuid.UUID{}, err
	}
	if len(items) <= size {
		return items, uuid.UUID{}, nil
	}
	return items[:size], id(items[size-1]), nil
}
