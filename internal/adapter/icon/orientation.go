package icon

import (
	"bytes"
	"encoding/binary"
	"image"
)

// orientation is how a camera held the picture, as the Exif data of a JPEG
// file numbers it: 1 is upright. Browsers turn such a picture before they show
// it, and ward has to, since it drops the Exif data.
type orientation int

// orientationOf reads the orientation of a JPEG file, and takes any other
// file, and one that does not say, for upright.
func orientationOf(file []byte) orientation {
	if !starts("\xff\xd8")(file) {
		return 1
	}
	for rest := file[2:]; len(rest) >= 4 && rest[0] == 0xff; {
		marker, length := rest[1], int(binary.BigEndian.Uint16(rest[2:]))
		// The pixels start at SOS, and Exif data is in an APP1 before them.
		if marker == 0xda || length < 2 || len(rest) < 2+length {
			return 1
		}
		segment := rest[4 : 2+length]
		if tiff, ok := bytes.CutPrefix(segment, []byte("Exif\x00\x00")); marker == 0xe1 && ok {
			return tiffOrientation(tiff)
		}
		rest = rest[2+length:]
	}
	return 1
}

// tiffOrientation finds the tag in the first directory of a TIFF header.
func tiffOrientation(tiff []byte) orientation {
	var order binary.ByteOrder
	switch {
	case starts("II*\x00")(tiff):
		order = binary.LittleEndian
	case starts("MM\x00*")(tiff):
		order = binary.BigEndian
	default:
		return 1
	}
	if len(tiff) < 8 {
		return 1
	}
	at := uint64(order.Uint32(tiff[4:]))
	if at+2 > uint64(len(tiff)) {
		return 1
	}
	const (
		tag, short = 0x0112, 3
		entry      = 12
	)
	entries := tiff[at+2:]
	for range order.Uint16(tiff[at:]) {
		if len(entries) < entry {
			return 1
		}
		if order.Uint16(entries) == tag && order.Uint16(entries[2:]) == short {
			if o := orientation(order.Uint16(entries[8:])); o >= 1 && o <= 8 {
				return o
			}
			return 1
		}
		entries = entries[entry:]
	}
	return 1
}

// apply turns a square picture upright.
func (o orientation) apply(m *image.RGBA) *image.RGBA {
	if o <= 1 {
		return m
	}
	last := m.Bounds().Dx() - 1
	out := image.NewRGBA(m.Bounds())
	for y := range last + 1 {
		for x := range last + 1 {
			fromX, fromY := x, y
			switch o {
			case 2:
				fromX = last - x
			case 3:
				fromX, fromY = last-x, last-y
			case 4:
				fromY = last - y
			case 5:
				fromX, fromY = y, x
			case 6:
				fromX, fromY = y, last-x
			case 7:
				fromX, fromY = last-y, last-x
			case 8:
				fromX, fromY = last-y, x
			}
			out.SetRGBA(x, y, m.RGBAAt(fromX, fromY))
		}
	}
	return out
}
