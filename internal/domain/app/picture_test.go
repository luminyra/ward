package app_test

import (
	"strings"
	"testing"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/app"
	"github.com/luminyra/ward/internal/domain/user"
)

func TestPictureURL(t *testing.T) {
	a, err := app.New(uuid.NewV7(), "Shop", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	const key, elsewhere = user.Picture("u1/ada.png"), user.Picture("https://photos.example.org/ada.png")
	if a.URLOf(key) != "" || a.URLOf("") != "" || a.URLOf(elsewhere) != string(elsewhere) {
		t.Fatalf("without a picture URL: %q, %q", a.URLOf(key), a.URLOf(elsewhere))
	}
	for template, want := range map[string]string{
		"https://cdn.example.com/{key}":             "https://cdn.example.com/u1/ada.png",
		"https://cdn.example.com/p/{key}@2x?w=96":   "https://cdn.example.com/p/u1/ada.png@2x?w=96",
		"https://api.example.com/picture?key={key}": "https://api.example.com/picture?key=u1/ada.png",
		"https://api.example.com?key={key}":         "https://api.example.com?key=u1/ada.png",
		"http://localhost:9000/pictures/{key}":      "http://localhost:9000/pictures/u1/ada.png",
	} {
		if err := a.SetPictureURL(template); err != nil {
			t.Errorf("%s: %v", template, err)
		}
		if got := a.URLOf(key); got != want || a.URLOf("") != "" || a.URLOf(elsewhere) != string(elsewhere) {
			t.Errorf("%s: %s", template, got)
		}
	}
	if err := a.SetPictureURL(" https://cdn.example.com/{key}\n"); err != nil || a.PictureURL() != "https://cdn.example.com/{key}" {
		t.Errorf("spaces around it: %v, %q", err, a.PictureURL())
	}
	held := a.PictureURL()
	for _, bad := range []string{
		"https://cdn.example.com/", "https://cdn.example.com/{key}/{key}", "https://{key}/a.png", "https://{key}.example.com/", "https://cdn.example.com{key}",
		"https://cdn.example.com/#{key}", "https://cdn.example.com/{key}#x", "https://ada:pw@cdn.example.com/{key}", "http://cdn.example.com/{key}",
		"ftp://cdn.example.com/{key}", "https:///{key}", "cdn.example.com/{key}", "/{key}", "{key}", "https:x/{key}", "https://cdn.example.com/{id}/{key}",
		"https://cdn.example.com/a b/{key}", "https://cdn.example.com/头/{key}", "https://cdn.example.com/%zz/{key}", "https://cdn.example.com/{key}%zz",
		"https://cdn.example.com/" + strings.Repeat("a", 2000) + "{key}",
	} {
		if err := a.SetPictureURL(bad); err == nil || a.PictureURL() != held {
			t.Errorf("%s was accepted", bad)
		}
	}
	if err := a.SetPictureURL(""); err != nil || a.PictureURL() != "" || a.URLOf(key) != "" {
		t.Fatalf("cleared: %v, %q", err, a.PictureURL())
	}
}

func TestPictureOfAProvider(t *testing.T) {
	const told = "https://photos.example.org/ada"
	for _, tc := range []struct {
		take       bool
		told, want string
	}{
		{true, told, told}, {false, told, ""}, {true, "", ""}, {true, "ada.png", ""}, {true, "http://photos.example.org/ada", ""},
	} {
		if got := (app.Provider{TakePicture: tc.take}).PictureOf(tc.told); string(got) != tc.want {
			t.Errorf("%+v: %q", tc, got)
		}
	}
}
