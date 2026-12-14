package passkey

import (
	"encoding/binary"
	"errors"
)

var errCBOR = errors.New("passkey: malformed CBOR")

// maxDepth bounds how deeply the items of an attestation nest.
const maxDepth = 8

// decode reads the first CBOR item of data (RFC 8949) and returns it with
// what follows. It reads what authenticators write: integers as int64, byte
// strings as []byte, text as string, arrays as []any, maps as map[any]any
// keyed by integers or text, booleans and null. Indefinite lengths, tags and
// floating-point numbers are refused.
func decode(data []byte, depth int) (item any, rest []byte, err error) {
	if len(data) == 0 || depth > maxDepth {
		return nil, nil, errCBOR
	}
	major, info := data[0]>>5, data[0]&0x1f
	if major == 7 {
		switch info {
		case 20, 21:
			return info == 21, data[1:], nil
		case 22:
			return nil, data[1:], nil
		}
		return nil, nil, errCBOR
	}
	n, data, err := argument(info, data[1:])
	if err != nil {
		return nil, nil, err
	}
	// Each element of a string, array or map takes a byte at least.
	if major >= 2 && major <= 5 && n > uint64(len(data)) {
		return nil, nil, errCBOR
	}
	// Arrays and maps grow as their elements are read, not by what they
	// claim to hold: claims at every level would cost many times the input.
	switch major {
	case 0, 1:
		if n > 1<<62 {
			return nil, nil, errCBOR
		}
		if major == 1 {
			return -1 - int64(n), data, nil //nolint:gosec // Checked above.
		}
		return int64(n), data, nil //nolint:gosec // Checked above.
	case 2:
		return data[:n:n], data[n:], nil
	case 3:
		return string(data[:n]), data[n:], nil
	case 4:
		items := []any{}
		for range n {
			var element any
			if element, data, err = decode(data, depth+1); err != nil {
				return nil, nil, err
			}
			items = append(items, element)
		}
		return items, data, nil
	case 5:
		m := map[any]any{}
		for range n {
			var key, value any
			if key, data, err = decode(data, depth+1); err != nil {
				return nil, nil, err
			}
			switch key.(type) {
			case int64, string:
			default:
				return nil, nil, errCBOR
			}
			if _, repeated := m[key]; repeated {
				return nil, nil, errCBOR
			}
			if value, data, err = decode(data, depth+1); err != nil {
				return nil, nil, err
			}
			m[key] = value
		}
		return m, data, nil
	}
	return nil, nil, errCBOR
}

// argument reads the number that follows an item's first byte.
func argument(info byte, data []byte) (uint64, []byte, error) {
	if info < 24 {
		return uint64(info), data, nil
	}
	if info > 27 {
		return 0, nil, errCBOR
	}
	size := 1 << (info - 24)
	if len(data) < size {
		return 0, nil, errCBOR
	}
	var whole [8]byte
	copy(whole[8-size:], data[:size])
	return binary.BigEndian.Uint64(whole[:]), data[size:], nil
}
