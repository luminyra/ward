package page_test

import (
	"fmt"
	"log"

	"uuid"

	"github.com/luminyra/ward/pkg/page"
)

type item struct {
	ID   uuid.UUID
	Name string
}

// ExampleFetch reads a list in pages of two. The caller keeps the cursor that
// Fetch returns and reads each page after it; the cursor is zero on the last
// page.
func ExampleFetch() {
	items := []item{
		{uuid.MustParse("00000000-0000-0000-0000-000000000001"), "alice"},
		{uuid.MustParse("00000000-0000-0000-0000-000000000002"), "bob"},
		{uuid.MustParse("00000000-0000-0000-0000-000000000003"), "carol"},
	}
	var after uuid.UUID
	// fetch reads the items after the cursor, as a query would.
	fetch := func(limit int) ([]item, error) {
		start := 0
		for i, it := range items {
			if it.ID == after {
				start = i + 1
			}
		}
		return items[start:min(start+limit, len(items))], nil
	}
	id := func(it item) uuid.UUID { return it.ID }
	for {
		batch, cursor, err := page.Fetch(2, id, fetch)
		if err != nil {
			log.Fatal(err)
		}
		for _, it := range batch {
			fmt.Println(it.Name)
		}
		if cursor == uuid.Nil() {
			break
		}
		after = cursor
	}
	// Output:
	// alice
	// bob
	// carol
}
