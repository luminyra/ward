package user

import (
	"net/url"
	"strings"

	"github.com/luminyra/veto"
)

// Picture says where a user's picture is, since ward keeps none itself: an
// https URL, which starts with https://, or a key that the apps of the pool
// understand, such as of an object in their storage. Empty is no picture.
type Picture string

// The longest pictures, in bytes.
const (
	maxPictureURL = 2000
	maxPictureKey = 512
)

const (
	pictureScheme = "https://"
	alphanumerics = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	// unreserved are the characters that mean themselves anywhere in a URL.
	unreserved = alphanumerics + "-._~"
	// urlCharacters are all that RFC 3986 allows in a URL.
	urlCharacters = unreserved + ":/?#[]@!$&'()*+,;=%"
)

// ParsePicture accepts an https URL with a host and without credentials, a
// key, or an empty string. A key is made of letters, digits, dots, hyphens,
// underscores and tildes, in segments between slashes, none of them empty, .
// or .., so that it stays what it is as a part of a URL.
func ParsePicture(s string) (Picture, error) {
	return Picture(s), veto.Field("picture", s, veto.NewRule("INVALID_PICTURE",
		"must be an https URL of up to 2000 bytes, or a key of up to 512 letters, digits, dots, hyphens, underscores, tildes and slashes",
		func(s string) bool { return s == "" || isPictureURL(s) || isPictureKey(s) }))
}

func isPictureURL(s string) bool {
	if len(s) > maxPictureURL || !strings.HasPrefix(s, pictureScheme) || strings.Trim(s, urlCharacters) != "" {
		return false
	}
	u, err := url.Parse(s)
	return err == nil && u.Hostname() != "" && u.User == nil
}

func isPictureKey(s string) bool {
	if len(s) > maxPictureKey {
		return false
	}
	for segment := range strings.SplitSeq(s, "/") {
		if segment == "" || segment == "." || segment == ".." || strings.Trim(segment, unreserved) != "" {
			return false
		}
	}
	return true
}

// IsURL reports whether p is a URL rather than a key, which has no colon.
func (p Picture) IsURL() bool { return strings.HasPrefix(string(p), pictureScheme) }
