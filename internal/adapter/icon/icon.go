// Package icon turns the image files that operators choose for their apps
// into icons: it reads a PNG, JPEG or WebP file, cuts its middle into a
// square, and encodes that anew in each of app.IconSizes. Nothing of the file
// but its pixels is kept, so no metadata, and nothing hidden behind the
// image, is served to anyone.
package icon

import (
	"bytes"
	"context"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"io"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/app"
	"golang.org/x/image/draw"
	"golang.org/x/image/webp"
)

const (
	// MaxBytes bounds the file.
	MaxBytes = 2 << 20
	// MaxSide bounds the width and the height, in pixels. A file says them
	// ahead of its pixels, so one that is small and unpacks to a huge image is
	// refused before it does.
	MaxSide = 2048
	// MinSide is the least that the largest icon can be made of without
	// turning into a blur.
	MinSide = 128
	// maxScans bounds the passes of a JPEG file over its pixels. Cameras and
	// programs write about ten; each of a small file's thousands would take as
	// long as the first.
	maxScans = 100
)

// format is a kind of file that Maker reads. A file is one by its first
// bytes, whatever its name says.
type format struct {
	is     func(file []byte) bool
	config func(io.Reader) (image.Config, error)
	decode func(io.Reader) (image.Image, error)
}

var formats = []format{
	{is: starts("\x89PNG\r\n\x1a\n"), config: png.DecodeConfig, decode: png.Decode},
	{is: starts("\xff\xd8\xff"), config: jpeg.DecodeConfig, decode: jpeg.Decode},
	{
		is:     func(file []byte) bool { return starts("RIFF")(file) && len(file) >= 12 && string(file[8:12]) == "WEBP" },
		config: webp.DecodeConfig, decode: webp.Decode,
	},
}

func starts(magic string) func([]byte) bool {
	return func(file []byte) bool { return bytes.HasPrefix(file, []byte(magic)) }
}

// Maker makes icons, one at a time, so that several large images take the
// memory of one. Use New.
type Maker struct{ turn chan struct{} }

// New returns a Maker.
func New() *Maker { return &Maker{turn: make(chan struct{}, 1)} }

// Make returns the icon of an image file. It reports a file that it cannot
// take as a validation error of the field image.
func (m *Maker) Make(ctx context.Context, file []byte) (app.Icon, error) {
	select {
	case m.turn <- struct{}{}:
		defer func() { <-m.turn }()
	case <-ctx.Done():
		return app.Icon{}, ctx.Err()
	}
	picture, turned, err := read(file)
	if err != nil {
		return app.Icon{}, refused(err)
	}
	images := make(map[int][]byte, len(app.IconSizes))
	for _, size := range app.IconSizes {
		if images[size], err = encode(turned.apply(scale(picture, size))); err != nil {
			return app.Icon{}, err
		}
	}
	return app.NewIcon(images), nil
}

func refused(err error) error {
	return veto.Field("image", "", func(string) error { return err })
}

// read decodes the file, if it is small enough, and says how the picture is
// turned.
func read(file []byte) (image.Image, orientation, error) {
	if len(file) > MaxBytes {
		return nil, 0, veto.Fail("ICON_FILE_SIZE", "must be a file of at most 2 MB")
	}
	for _, f := range formats {
		if !f.is(file) {
			continue
		}
		size, err := f.config(bytes.NewReader(file))
		switch {
		case err != nil:
			return nil, 0, unreadable()
		case size.Width > MaxSide || size.Height > MaxSide:
			return nil, 0, veto.Fail("ICON_TOO_LARGE", "must be at most 2048 pixels wide and high")
		case size.Width < MinSide || size.Height < MinSide:
			return nil, 0, veto.Fail("ICON_TOO_SMALL", "must be at least 128 pixels wide and high")
		}
		if animated(file) || bytes.Count(file, []byte("\xff\xda")) > maxScans && starts("\xff\xd8")(file) {
			return nil, 0, unreadable()
		}
		picture, err := f.decode(bytes.NewReader(file))
		if err != nil {
			return nil, 0, unreadable()
		}
		return picture, orientationOf(file), nil
	}
	return nil, 0, veto.Fail("ICON_FORMAT", "must be a PNG, JPEG or WebP image")
}

// animated reports whether a PNG file is an animation, whose first frame alone
// png would read: it says so in a chunk ahead of the pixels.
func animated(file []byte) bool {
	const signature, overhead = 8, 12 // of a chunk: its length, name and checksum
	if !starts("\x89PNG")(file) {
		return false
	}
	for rest := file[signature:]; len(rest) >= overhead; {
		name, length := string(rest[4:8]), uint64(binary.BigEndian.Uint32(rest))
		if name == "acTL" || name == "IDAT" || length > uint64(len(rest)-overhead) {
			return name == "acTL"
		}
		rest = rest[overhead+length:]
	}
	return false
}

func unreadable() error {
	return veto.Fail("ICON_UNREADABLE", "cannot be read: the file is damaged, or an animation")
}

// scale draws the square in the middle of the picture in a size.
func scale(picture image.Image, size int) *image.RGBA {
	b := picture.Bounds()
	side := min(b.Dx(), b.Dy())
	corner := b.Min.Add(image.Pt((b.Dx()-side)/2, (b.Dy()-side)/2))
	out := image.NewRGBA(image.Rect(0, 0, size, size))
	draw.CatmullRom.Scale(out, out.Bounds(), picture, image.Rectangle{Min: corner, Max: corner.Add(image.Pt(side, side))}, draw.Src, nil)
	return out
}

func encode(m image.Image) ([]byte, error) {
	var out bytes.Buffer
	if err := (&png.Encoder{CompressionLevel: png.BestCompression}).Encode(&out, m); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
