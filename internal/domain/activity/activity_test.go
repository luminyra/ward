package activity

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
	"uuid"
)

func TestNewClient(t *testing.T) {
	for given, want := range map[string]string{
		"Mozilla/5.0 (Macintosh)":       "Mozilla/5.0 (Macintosh)",
		" curl/8\r\nX: y\x00\x7f ":      "curl/8X: y",
		"bad\xffbytes":                  "badbytes",
		strings.Repeat("a", 300):        strings.Repeat("a", 256),
		strings.Repeat("a", 255) + "é上": strings.Repeat("a", 255),
	} {
		if got := NewClient("203.0.113.7", given); got.UserAgent != want || got.IP != "203.0.113.7" {
			t.Errorf("NewClient(%q) = %q", given, got.UserAgent)
		}
	}
}

func TestEventsCarryTheClient(t *testing.T) {
	if ClientFrom(t.Context()) != (Client{}) {
		t.Fatal("a context without a client has one")
	}
	c := Client{IP: "203.0.113.7", UserAgent: "test"}
	at, userID := time.Now(), uuid.NewV7()
	e := NewEvent(WithClient(t.Context(), c), userID, SignedIn, at)
	if e.Client != c || e.UserID != userID || e.Kind != SignedIn || !e.At.Equal(at) || e.ID == (uuid.UUID{}) {
		t.Fatalf("got %+v", e)
	}
}

// events is a repository of the events it holds, newest first.
type events struct {
	Repository
	held []*Event
	page Page
	err  error
}

func (r *events) ListOfUser(_ context.Context, _ uuid.UUID, page Page) ([]*Event, error) {
	r.page = page
	return r.held[:min(len(r.held), page.Limit)], r.err
}

func TestList(t *testing.T) {
	r := &events{}
	for range 3 {
		r.held = append(r.held, &Event{ID: uuid.NewV7()})
	}
	got, next, err := List(t.Context(), r, uuid.NewV7(), uuid.UUID{}, 2)
	if err != nil || len(got) != 2 || next != got[1].ID || r.page.Limit != 3 {
		t.Fatalf("got %d, %v", len(got), err)
	}
	if got, next, _ := List(t.Context(), r, uuid.NewV7(), next, 0); len(got) != 3 || next != (uuid.UUID{}) || r.page.Limit != 51 {
		t.Fatalf("the last page: %d, limit %d", len(got), r.page.Limit)
	}
	if _, _, _ = List(t.Context(), r, uuid.NewV7(), next, 1000); r.page.Limit != 201 {
		t.Fatalf("limit %d, want the largest page", r.page.Limit)
	}
	r.err = errors.New("broken")
	if _, _, err := List(t.Context(), r, uuid.NewV7(), next, 1); !errors.Is(err, r.err) {
		t.Fatalf("got %v", err)
	}
}
