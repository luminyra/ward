package ward_test

import (
	"context"
	"errors"
	"testing"

	"github.com/luminyra/dove"
	"github.com/luminyra/resil"
	"github.com/luminyra/ward/event"
	ward "github.com/luminyra/ward/sdk/go"
)

// A receiver that names its app is told of that app's events alone, and a
// consumer gives up on another's.
func TestEventsOfOneApp(t *testing.T) {
	told := 0
	e := ward.Events{User: func(context.Context, event.Message[event.UserData]) error { told++; return nil }}
	for _, c := range []struct {
		app, body string
		ok        bool
	}{
		{"shop", `{"type":"user.updated","data":{"appId":"shop"}}`, true},
		{"", `{"type":"user.updated","data":{"appId":"shop"}}`, true},
		{"blog", `{"type":"user.updated","data":{"appId":"shop"}}`, false},
		{"shop", `{"type":"user.updated","data":{}}`, false},
	} {
		told, e.AppID = 0, c.app
		err := e.Handle(t.Context(), "e1", []byte(c.body))
		if (err == nil) != c.ok || (told == 1) != c.ok || err != nil && !errors.Is(err, event.ErrMalformed) {
			t.Errorf("app %q, %s: told %d times, %v", c.app, c.body, told, err)
		}
	}
	e.AppID = "blog"
	if err := e.Dove()(t.Context(), dove.Message{ID: "e1", Payload: []byte(`{"type":"user.updated","data":{"appId":"shop"}}`)}); !resil.IsStop(err) {
		t.Errorf("another app's event is tried again: %v", err)
	}
}
