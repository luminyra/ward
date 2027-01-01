package accounts_test

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/activity"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

func TestDisableForATime(t *testing.T) {
	w := newWorld(t)
	ada, ctx, appID := w.register("ada@example.test", user.Active, true), t.Context(), w.app.ID()
	o := w.operator()
	for _, bad := range []user.Disabling{{Until: now}, {Until: now.Add(-time.Hour)}, {Reason: strings.Repeat("x", user.MaxDisableReason+1)}, {Reason: "a\nb"}} {
		if _, err := o.Disable(ctx, appID, ada.ID(), bad); len(violations(err)) != 1 || !w.users[ada.ID()].CanSignIn() {
			t.Errorf("%+v: %v", bad, err)
		}
	}
	day := now.Add(24 * time.Hour)
	off, err := o.Disable(ctx, appID, ada.ID(), user.Disabling{Reason: " spam ", Until: day})
	if err != nil || off.CanSignIn() || off.Disabling() != (user.Disabling{Reason: "spam", Until: day}) {
		t.Fatalf("%+v, %v", off.Disabling(), err)
	}

	at := func(when time.Time) bool {
		t.Helper()
		o := w.operator()
		o.Clock = clock.Fixed(when)
		if err := o.EnableDue(ctx, ada.ID()); err != nil {
			t.Fatal(err)
		}
		return w.users[ada.ID()].CanSignIn()
	}
	if at(day.Add(-time.Second)) {
		t.Fatal("enabled too soon")
	}
	// The end was moved after housekeeping had read it.
	if _, err := o.Disable(ctx, appID, ada.ID(), user.Disabling{Reason: "spam", Until: day.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	if at(day) {
		t.Fatal("enabled before the new end")
	}
	if !at(day.Add(time.Hour)) || w.users[ada.ID()].Disabling() != (user.Disabling{}) {
		t.Fatal("still disabled")
	}
	at(day.Add(2 * time.Hour))
	if want := []activity.Kind{activity.Disabled, activity.Disabled, activity.Enabled}; !slices.Equal(w.happened(), want) {
		t.Errorf("recorded %v", w.happened())
	}

	// One without an end stays, and one who is gone is no error.
	if _, err := o.Disable(ctx, appID, ada.ID(), user.Disabling{}); err != nil {
		t.Fatal(err)
	}
	if at(day.Add(1000 * 24 * time.Hour)) {
		t.Fatal("enabled without an end")
	}
	if err := o.EnableDue(ctx, uuid.NewV7()); err != nil {
		t.Error(err)
	}
	w.fail["events"] = errors.New("broken")
	w.users[ada.ID()].Disable(user.Disabling{Until: now})
	if err := w.operator().EnableDue(ctx, ada.ID()); !errors.Is(err, w.fail["events"]) || w.users[ada.ID()].CanSignIn() {
		t.Errorf("an unrecorded enable stuck: %v", err)
	}
}
