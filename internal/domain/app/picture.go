package app

import (
	"net/url"
	"strings"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/user"
)

// pictureKey stands for the key of a user's picture in a PictureURL.
const pictureKey = "{key}"

// PictureURL is the URL of a picture that a user has by key, with {key} in
// the key's place, such as https://cdn.example.com/{key}. An empty one means
// the app has not said where its pictures are.
type PictureURL string

// SetPictureURL sets where the pictures are that users have by key, or clears
// it with an empty string. It takes an https URL, or http on a loopback host
// during development, without credentials or a fragment, that has {key} once,
// in its path or query.
func (a *App) SetPictureURL(s string) error {
	s = strings.TrimSpace(s)
	if err := veto.Field("picture_url", s, veto.NewRule("INVALID_PICTURE_URL",
		"must be a URL with {key} once in its path or query, such as https://cdn.example.com/{key}",
		func(s string) bool { return s == "" || isPictureURL(s) })); err != nil {
		return err
	}
	a.pictureURL = PictureURL(s)
	return nil
}

func isPictureURL(s string) bool {
	before, after, ok := strings.Cut(s, pictureKey)
	if !ok || len(s) > maxLinkLength || strings.Contains(s, "#") ||
		strings.ContainsFunc(before+after, func(r rune) bool { return r <= ' ' || r >= 0x7f || strings.ContainsRune("\"<>\\^`{|}", r) }) {
		return false
	}
	// What comes before the key must end the host already.
	head, err := url.Parse(before)
	if err != nil || head.Path == "" && head.RawQuery == "" {
		return false
	}
	u, err := url.Parse(before + "key" + after)
	if err != nil || u.Opaque != "" || u.User != nil || u.Hostname() == "" {
		return false
	}
	return u.Scheme == "https" || u.Scheme == "http" && veto.Loopback(strings.ToLower(u.Hostname()))
}

// PictureURL is where the pictures are that users have by key.
func (a *App) PictureURL() PictureURL { return a.pictureURL }

// PictureOf returns what an account made at a sign-in with the provider takes
// of the picture that the provider tells: nothing unless TakePicture is set,
// and then only a URL that ward can keep, since a key would not be the app's.
func (p Provider) PictureOf(told string) user.Picture {
	picture, err := user.ParsePicture(told)
	if !p.TakePicture || err != nil || !picture.IsURL() {
		return ""
	}
	return picture
}

// URLOf returns the URL of a user's picture, or an empty string for one the
// app has no URL of: none, or a key while no PictureURL is set. A key needs
// no escaping, by what user.ParsePicture accepts.
func (a *App) URLOf(p user.Picture) string {
	switch {
	case p.IsURL():
		return string(p)
	case p == "":
		return ""
	default:
		return strings.Replace(string(a.pictureURL), pictureKey, string(p), 1)
	}
}
