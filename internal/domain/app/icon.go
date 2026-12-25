package app

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"time"
	"uuid"

	"github.com/luminyra/ward/internal/domain/activity"
)

// ErrNoIcon reports an icon, or one of its sizes, that there is not.
var ErrNoIcon = errors.New("app: no such icon")

// IconSizes are the widths, in pixels, in which an icon is kept. Icons are
// square.
var IconSizes = []int{64, 128, 256}

// Icon is the picture of an app, as PNG images that ward encoded itself, one
// for each of IconSizes.
type Icon struct {
	images map[int][]byte
}

// NewIcon takes an image for each of IconSizes.
func NewIcon(images map[int][]byte) Icon { return Icon{images: images} }

// Image returns the icon in a size, or nil for one it is not kept in.
func (i Icon) Image(size int) []byte { return i.images[size] }

// Digest names the icon by its content: another icon has another one, so
// that whoever has fetched it may keep it for good.
func (i Icon) Digest() string {
	h := sha256.New()
	for _, size := range IconSizes {
		// Each image counts apart from the next.
		sum := sha256.Sum256(i.images[size])
		h.Write(sum[:])
	}
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// IconSize reports whether icons are kept in a size.
func IconSize(size int) bool { return slices.Contains(IconSizes, size) }

// SetIcon says which icon the app has, by its Digest, or none with an empty
// string.
func (a *App) SetIcon(digest string) { a.icon = digest }

// Icon is the Digest of the app's icon, or empty for an app without one.
func (a *App) Icon() string { return a.icon }

// IconRepository stores the images of icons.
type IconRepository interface {
	// Put stores the app's icon in place of the one it had.
	Put(ctx context.Context, appID uuid.UUID, icon Icon) error
	// Delete removes the app's icon, if it has one.
	Delete(ctx context.Context, appID uuid.UUID) error
	// Image returns the app's icon in one of IconSizes. It fails with
	// ErrNoIcon unless that is still the icon with the digest.
	Image(ctx context.Context, appID uuid.UUID, digest string, size int) ([]byte, error)
}

// EventKind is a kind of Event.
type EventKind string

const (
	// IconSet: the app has a new icon.
	IconSet EventKind = "icon_set"
	// IconRemoved: the app has no icon any more.
	IconRemoved EventKind = "icon_removed"
	// SecretKeyCreated: the app has another secret key, which may do all that
	// a backend may.
	SecretKeyCreated EventKind = "secret_key_created"
	// ReadOnlyKeyCreated: the app has another secret key, which only reads.
	ReadOnlyKeyCreated EventKind = "read_only_key_created"
	// SecretKeyRevoked: one of the app's secret keys, of either sort, works no
	// more.
	SecretKeyRevoked EventKind = "secret_key_revoked"
)

// Event is one thing an operator did to an app. It goes when the app does.
type Event struct {
	ID    uuid.UUID
	AppID uuid.UUID
	Kind  EventKind
	// UserID is the operator who did it, or zero for the holder of the admin
	// token and for a user who is deleted since.
	UserID uuid.UUID
	At     time.Time
	Client activity.Client
	// KeyHint is how the secret key ends that it is about, if it is about one.
	KeyHint string
}

// EventRepository stores what operators did to apps.
type EventRepository interface {
	// Add stores the event, in the transaction of ctx if there is one, so
	// that it is kept only if what it records is.
	Add(ctx context.Context, e *Event) error
	// ListOfApp returns some of the app's events, newest first.
	ListOfApp(ctx context.Context, appID uuid.UUID, page activity.Page) ([]*Event, error)
	// DeleteBefore forgets the events older than t and returns how many there
	// were.
	DeleteBefore(ctx context.Context, t time.Time) (int64, error)
}
