package icon

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"slices"
	"testing"

	"github.com/luminyra/veto"
	"github.com/luminyra/ward/internal/domain/app"
)

const (
	// lossless is 160 × 128, red with 16 pixels of blue at the left and the
	// right.
	lossless = "UklGRiwAAABXRUJQVlA4TCAAAAAvn8AfAA8wHoP8j//5Dx6QSdvEv+meczAi+j8BNPP1AA=="
	// halved is 128 × 128, lossy, clear at the left and red at the right.
	halved = "UklGRqwAAABXRUJQVlA4WAoAAAAQAAAAfwAAfwAAQUxQSBYAAAABDzD/EREahASE/6clE5SI/k8Aaf4eVlA4IHAAAADQBwCdASqAAIAAPjEYikQiIaESTxwAIAMEs7dwuOy4D8AABy09Y+7w5s1paZ9owfhzi02z3SwtwhxH5gL8sRkxjiQDHmxgAAD+/7pk//ioP//8wSvyDdqH//6XB+lwfpcH/ouAzDvesd71jvesOAAA"
)

var (
	red   = color.NRGBA{R: 200, G: 30, B: 30, A: 255}
	green = color.NRGBA{G: 160, A: 255}
	blue  = color.NRGBA{B: 255, A: 255}
)

func paint(w, h int, at func(x, y int) color.NRGBA) *image.NRGBA {
	m := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			m.SetNRGBA(x, y, at(x, y))
		}
	}
	return m
}

func pngOf(t *testing.T, m image.Image) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := png.Encode(&out, m); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func jpegOf(t *testing.T, m image.Image) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, m, &jpeg.Options{Quality: 95}); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func decoded(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.StdEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// made reads the largest image that a file makes, after checking that each
// size is what it says.
func made(t *testing.T, file []byte) image.Image {
	t.Helper()
	icon, err := New().Make(t.Context(), file)
	if err != nil {
		t.Fatal(err)
	}
	var m image.Image
	for _, size := range app.IconSizes {
		if m, err = png.Decode(bytes.NewReader(icon.Image(size))); err != nil || m.Bounds() != image.Rect(0, 0, size, size) {
			t.Fatalf("size %d: %v, %v", size, m, err)
		}
	}
	return m
}

func near(m image.Image, x, y int, want color.NRGBA) bool {
	got := color.NRGBAModel.Convert(m.At(x, y)).(color.NRGBA)
	if want.A == 0 {
		return got.A == 0
	}
	off := func(a, b uint8) bool { return max(a, b)-min(a, b) > 12 }
	return !off(got.R, want.R) && !off(got.G, want.G) && !off(got.B, want.B) && !off(got.A, want.A)
}

func TestMakeCutsTheMiddle(t *testing.T) {
	wide := paint(320, 200, func(x, _ int) color.NRGBA {
		if x < 60 || x >= 260 {
			return blue
		}
		return red
	})
	tall := paint(200, 320, func(_, y int) color.NRGBA {
		if y < 60 || y >= 260 {
			return blue
		}
		return red
	})
	for name, file := range map[string][]byte{
		"wide PNG": pngOf(t, wide), "tall PNG": pngOf(t, tall), "JPEG": jpegOf(t, wide), "WebP": decoded(t, lossless),
	} {
		m := made(t, file)
		for _, at := range []image.Point{{4, 4}, {251, 4}, {128, 128}, {4, 251}, {251, 251}} {
			if !near(m, at.X, at.Y, red) {
				t.Errorf("%s: %v at %v", name, m.At(at.X, at.Y), at)
			}
		}
	}
}

func TestMakeKeepsWhatIsClear(t *testing.T) {
	half := paint(256, 256, func(x, _ int) color.NRGBA {
		if x < 128 {
			return color.NRGBA{}
		}
		return red
	})
	for name, file := range map[string][]byte{"PNG": pngOf(t, half), "WebP": decoded(t, halved)} {
		m := made(t, file)
		if !near(m, 20, 128, color.NRGBA{}) || !near(m, 235, 128, red) {
			t.Errorf("%s: %v and %v", name, m.At(20, 128), m.At(235, 128))
		}
	}
}

// exif puts an orientation into a JPEG file, as cameras do, with a text that
// must not be served.
func exif(file []byte, order binary.AppendByteOrder, o uint16) []byte {
	tiff := []byte("II*\x00")
	if order == binary.AppendByteOrder(binary.BigEndian) {
		tiff = []byte("MM\x00*")
	}
	tiff = order.AppendUint32(tiff, 8)
	tiff = order.AppendUint16(tiff, 2)
	tiff = order.AppendUint16(order.AppendUint16(tiff, 0x010e), 2)
	tiff = order.AppendUint32(order.AppendUint32(tiff, 4), 0)
	tiff = order.AppendUint16(order.AppendUint16(tiff, 0x0112), 3)
	tiff = order.AppendUint16(order.AppendUint16(order.AppendUint32(tiff, 1), o), 0)
	segment := append([]byte("Exif\x00\x00"), tiff...)
	segment = append(segment, "taken at home"...)
	head := binary.BigEndian.AppendUint16([]byte{0xff, 0xd8, 0xff, 0xe1}, uint16(len(segment)+2))
	return append(append(head, segment...), file[2:]...)
}

func TestMakeTurnsPhotosAndDropsMetadata(t *testing.T) {
	// Red at the top left, green at the top right, blue below.
	upright := paint(256, 256, func(x, y int) color.NRGBA {
		switch {
		case y >= 128:
			return blue
		case x < 128:
			return red
		}
		return green
	})
	// Where the colors of the top left, top right and bottom left corner of the
	// file are to be found, by orientation.
	const low, high = 40, 215
	tl, tr, bl, br := image.Pt(low, low), image.Pt(high, low), image.Pt(low, high), image.Pt(high, high)
	for o, at := range map[uint16][3]image.Point{
		0: {tl, tr, bl}, 1: {tl, tr, bl}, 2: {tr, tl, br}, 3: {br, bl, tr}, 4: {bl, br, tl},
		5: {tl, bl, tr}, 6: {tr, br, tl}, 7: {br, tr, bl}, 8: {bl, tl, br}, 9: {tl, tr, bl},
	} {
		for _, order := range []binary.AppendByteOrder{binary.LittleEndian, binary.BigEndian} {
			file := exif(jpegOf(t, upright), order, o)
			m := made(t, file)
			if !near(m, at[0].X, at[0].Y, red) || !near(m, at[1].X, at[1].Y, green) || !near(m, at[2].X, at[2].Y, blue) {
				t.Errorf("orientation %d, %v: %v %v %v", o, order, m.At(at[0].X, at[0].Y), m.At(at[1].X, at[1].Y), m.At(at[2].X, at[2].Y))
			}
			icon, _ := New().Make(t.Context(), file)
			if bytes.Contains(icon.Image(256), []byte("home")) {
				t.Fatal("the metadata is kept")
			}
		}
	}
}

func TestOrientationOfDamagedData(t *testing.T) {
	whole := exif([]byte{0xff, 0xd8, 0xff, 0xda, 0, 2}, binary.LittleEndian, 6)
	if orientationOf(whole) != 6 {
		t.Fatal("not read")
	}
	// The last 4 bytes are of the segment after it.
	for cut := range len(whole) - 4 {
		if o := orientationOf(whole[:cut]); o != 1 {
			t.Errorf("cut at %d: %d", cut, o)
		}
	}
	// The first directory is said to be far past the end.
	far := bytes.Replace(whole, []byte("II*\x00\x08\x00\x00\x00"), []byte("II*\x00\xff\xff\xff\xff"), 1)
	none := bytes.Replace(whole, []byte("II*"), []byte("XX*"), 1)
	if orientationOf(far) != 1 || orientationOf(none) != 1 || orientationOf([]byte("\xff\xd8\xff\xe1\x00\x01")) != 1 {
		t.Fatal("damaged data was believed")
	}
}

// bomb is a PNG file of a few bytes that says it is huge.
func bomb(t *testing.T, w, h uint32) []byte {
	t.Helper()
	file := pngOf(t, paint(1, 1, func(int, int) color.NRGBA { return red }))
	// The header is a chunk after the 8 bytes of the signature and a length,
	// with the size first and a checksum of its 17 bytes last.
	header := file[12:29]
	binary.BigEndian.PutUint32(header[4:], w)
	binary.BigEndian.PutUint32(header[8:], h)
	binary.BigEndian.PutUint32(file[29:], crc32.ChecksumIEEE(header))
	return file
}

// moving is a PNG file with the chunk that says it is an animation.
func moving(t *testing.T, m image.Image) []byte {
	t.Helper()
	const header = 33 // the signature and the first chunk
	file := pngOf(t, m)
	chunk := append([]byte{0, 0, 0, 8}, "acTL\x00\x00\x00\x02\x00\x00\x00\x00"...)
	chunk = binary.BigEndian.AppendUint32(chunk, crc32.ChecksumIEEE(chunk[4:]))
	return slices.Concat(file[:header], chunk, file[header:])
}

// scanned is a progressive JPEG file that passes over its pixels scans times,
// in 18 bytes each.
func scanned(t *testing.T, scans int) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, image.NewGray(image.Rect(0, 0, 2048, 2048)), nil); err != nil {
		t.Fatal(err)
	}
	file := out.Bytes()
	head := bytes.Clone(file[:bytes.Index(file, []byte("\xff\xda"))])
	head[bytes.Index(head, []byte("\xff\xc0"))+1] = 0xc2
	// One code, for a run of blocks that this pass leaves alone.
	head = append(head, "\xff\xc4\x00\x14\x10\x01\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\x00\xe0"...)
	scan := []byte("\xff\xda\x00\x08\x01\x01\x00\x01\x3f\x00\x7f\xfe\xff\x00\xfd\xff\x00\xff\x00")
	return slices.Concat(head, bytes.Repeat(scan, scans), []byte("\xff\xd9"))
}

func TestMakeTakesAFewScans(t *testing.T) {
	if _, err := New().Make(t.Context(), scanned(t, 10)); err != nil {
		t.Fatal(err)
	}
}

func TestMakeRefuses(t *testing.T) {
	plain := paint(200, 200, func(int, int) color.NRGBA { return red })
	var animation bytes.Buffer
	if err := gif.Encode(&animation, plain, nil); err != nil {
		t.Fatal(err)
	}
	webpFile := decoded(t, lossless)
	hugeWebP := bytes.Clone(webpFile)
	// The size of a lossless WebP is 14 bits each, minus one, after the 0x2f.
	copy(hugeWebP[21:], []byte{0xff, 0xff, 0xff, 0x0f})
	// A header that says a small size before an image of a larger one.
	lying := []byte("RIFF\x00\x00\x00\x00WEBPVP8X\x0a\x00\x00\x00\x00\x00\x00\x00\xc7\x00\x00\xc7\x00\x00")
	lying = append(lying, hugeWebP[12:]...)
	binary.LittleEndian.PutUint32(lying[4:], uint32(len(lying)-8))
	animated := bytes.Replace(lying[:30], []byte("VP8X\x0a\x00\x00\x00\x00"), []byte("VP8X\x0a\x00\x00\x00\x02"), 1)
	animated = append(bytes.Clone(animated), "ANIM\x06\x00\x00\x00\x00\x00\x00\x00\x00\x00"...)
	binary.LittleEndian.PutUint32(animated[4:], uint32(len(animated)-8))
	damaged := pngOf(t, plain)
	for name, tc := range map[string]struct {
		file []byte
		code string
	}{
		"nothing":            {nil, "ICON_FORMAT"},
		"SVG":                {[]byte(`<svg xmlns="http://www.w3.org/2000/svg"><script/></svg>`), "ICON_FORMAT"},
		"GIF":                {animation.Bytes(), "ICON_FORMAT"},
		"a page named .png":  {[]byte("<!doctype html>"), "ICON_FORMAT"},
		"other RIFF":         {[]byte("RIFF\x00\x00\x00\x00WAVEfmt "), "ICON_FORMAT"},
		"cut RIFF":           {[]byte("RIFF"), "ICON_FORMAT"},
		"too many bytes":     {append(pngOf(t, plain), make([]byte, MaxBytes)...), "ICON_FILE_SIZE"},
		"PNG bomb":           {bomb(t, 50000, 50000), "ICON_TOO_LARGE"},
		"one side too long":  {bomb(t, 2049, 200), "ICON_TOO_LARGE"},
		"WebP bomb":          {hugeWebP, "ICON_TOO_LARGE"},
		"lying WebP":         {lying, "ICON_UNREADABLE"},
		"animated WebP":      {animated, "ICON_UNREADABLE"},
		"animated PNG":       {moving(t, plain), "ICON_UNREADABLE"},
		"JPEG of many scans": {scanned(t, maxScans+1), "ICON_UNREADABLE"},
		"too small":          {pngOf(t, paint(200, 127, func(int, int) color.NRGBA { return red })), "ICON_TOO_SMALL"},
		"only a signature":   {[]byte("\x89PNG\r\n\x1a\n"), "ICON_UNREADABLE"},
		"cut in the middle":  {damaged[:len(damaged)/2], "ICON_UNREADABLE"},
		"a JPEG cut short":   {jpegOf(t, plain)[:400], "ICON_UNREADABLE"},
		"no pixels, 200x200": {bomb(t, 200, 200), "ICON_UNREADABLE"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := New().Make(t.Context(), tc.file)
			refused, ok := errors.AsType[*veto.Error](err)
			if !ok || len(refused.Violations) != 1 || refused.Violations[0].Reason != tc.code || refused.Violations[0].Field != "image" {
				t.Fatalf("got %v, want %s", err, tc.code)
			}
		})
	}
}

func TestMakeWaitsItsTurn(t *testing.T) {
	m := New()
	m.turn <- struct{}{}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := m.Make(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v", err)
	}
}

func TestDigestFollowsTheContent(t *testing.T) {
	m := New()
	of := func(c color.NRGBA) string {
		icon, err := m.Make(t.Context(), pngOf(t, paint(200, 200, func(int, int) color.NRGBA { return c })))
		if err != nil {
			t.Fatal(err)
		}
		return icon.Digest()
	}
	if a := of(red); len(a) != 32 || a != of(red) || a == of(blue) {
		t.Fatalf("got %q, %q and %q", a, of(red), of(blue))
	}
}
