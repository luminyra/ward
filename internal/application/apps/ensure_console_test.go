package apps_test

import (
	"errors"
	"slices"
	"testing"

	"github.com/luminyra/ward/internal/application/apps"
	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
	"github.com/luminyra/ward/pkg/clock"
)

func TestEnsureConsole(t *testing.T) {
	s := newStore()
	m := &apps.Manager{Apps: s, Keys: keyStore{s}, Cache: &cache{}, Clock: clock.Fixed(now), Console: app.ConsoleID}
	ctx := t.Context()
	for _, bad := range []string{"", "console", "http://console.example.com", "https://console.example.com/?a=b", "https://u@console.example.com"} {
		if _, err := m.EnsureConsole(ctx, bad); err == nil {
			t.Errorf("%q was taken", bad)
		}
	}
	if len(s.apps) != 0 {
		t.Fatal("an app was made for a bad URL")
	}
	for range 2 {
		if _, err := m.EnsureConsole(ctx, "https://Console.example.com"); err != nil {
			t.Fatal(err)
		}
	}
	a, err := m.EnsureConsole(ctx, "http://localhost:8082/ward")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"http://localhost:8082/ward/", "https://console.example.com/"}
	if a.ID() != app.ConsoleID || !slices.Equal(a.Redirects().URIs, want) || !slices.Equal(a.Redirects().PostLogoutURIs, want) ||
		!slices.Equal(a.AllowedOrigins(), []app.Origin{"http://localhost:8082", "https://console.example.com"}) {
		t.Fatalf("got %+v %v", a.Redirects(), a.AllowedOrigins())
	}
	if a.SignsUp(user.EmailKind) || a.SignsUp(user.UsernameKind) {
		t.Error("strangers may sign up")
	}
	if _, err := m.SetSignUp(ctx, a.ID(), []user.Kind{user.EmailKind}, ""); err == nil {
		t.Error("sign-up was opened")
	}
	if err := m.Delete(ctx, a.ID(), a.Name()); !errors.Is(err, app.ErrConsole) {
		t.Errorf("delete: %v", err)
	}
}
