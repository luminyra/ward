package passkey

import (
	"errors"
	"reflect"
	"runtime"
	"testing"
)

func TestDecode(t *testing.T) {
	for _, tc := range []struct {
		in   []byte
		want any
	}{
		{[]byte{0x00}, int64(0)},
		{[]byte{0x18, 0x64}, int64(100)},
		{[]byte{0x19, 0x01, 0x00}, int64(256)},
		{[]byte{0x26}, int64(-7)},
		{[]byte{0x39, 0x01, 0x00}, int64(-257)},
		{[]byte{0x42, 1, 2}, []byte{1, 2}},
		{[]byte{0x62, 'h', 'i'}, "hi"},
		{[]byte{0x82, 0x01, 0xf5}, []any{int64(1), true}},
		{[]byte{0xa2, 0x01, 0xf4, 0x61, 'a', 0xf6}, map[any]any{int64(1): false, "a": nil}},
	} {
		got, rest, err := decode(append(tc.in, 0xff), 0)
		if err != nil || !reflect.DeepEqual(got, tc.want) || len(rest) != 1 {
			t.Errorf("%x: got %#v, %v, %v", tc.in, got, rest, err)
		}
	}
	deep := []byte{}
	for range maxDepth + 2 {
		deep = append(deep, 0x81)
	}
	for name, in := range map[string][]byte{
		"nothing":            {},
		"a cut number":       {0x19, 0x01},
		"an indefinite one":  {0x9f},
		"a reserved size":    {0x1c},
		"a huge number":      {0x1b, 0xff, 0, 0, 0, 0, 0, 0, 0},
		"a cut string":       {0x45, 1},
		"a huge array":       {0x9a, 0xff, 0xff, 0xff, 0xff},
		"a cut array":        {0x82, 0x01},
		"a cut map":          {0xa1, 0x01},
		"a map of one half":  {0xa2, 0x01, 0x02},
		"an array as key":    {0xa1, 0x80, 0x01},
		"a key twice":        {0xa2, 0x01, 0x01, 0x01, 0x02},
		"a tag":              {0xc0, 0x00},
		"a float":            {0xfa, 0, 0, 0, 0},
		"nesting beyond use": append(deep, 0x00),
	} {
		if _, _, err := decode(in, 0); err == nil {
			t.Errorf("%s was read", name)
		}
	}
}

// What an item claims to hold costs nothing until it is there.
func TestDecodeAllocatesByWhatItReads(t *testing.T) {
	// Arrays and maps that each claim the rest of the input, nested as deeply
	// as they may be.
	const size = 60 << 10
	for name, head := range map[string][]byte{"arrays": {0x99, 0xc0, 0x00}, "maps": {0xb9, 0xc0, 0x00, 0x00}} {
		in := make([]byte, size)
		for i := range maxDepth {
			copy(in[i*len(head):], head)
		}
		var before, after runtime.MemStats
		runtime.ReadMemStats(&before)
		_, _, err := decode(in, 0)
		runtime.ReadMemStats(&after)
		if got := after.TotalAlloc - before.TotalAlloc; err == nil || got > 8<<20 {
			t.Errorf("%s: allocated %d bytes, %v", name, got, err)
		}
	}
}

func TestLargeKeysAreRefused(t *testing.T) {
	modulus := make([]byte, maxRSABits/8+1)
	for i := range modulus {
		modulus[i] = 0xff
	}
	key := map[any]any{int64(1): int64(3), int64(3): int64(algRS256), int64(-1): modulus, int64(-2): []byte{1, 0, 1}}
	if _, err := coseKey(key); !errors.Is(err, ErrInvalid) {
		t.Errorf("a key over %d bits: %v", maxRSABits, err)
	}
	key[int64(-1)] = modulus[1:]
	if _, err := coseKey(key); err != nil {
		t.Errorf("a key of %d bits: %v", maxRSABits, err)
	}
	if _, err := ParseAssertion(make([]byte, maxResponse+1)); !errors.Is(err, ErrInvalid) {
		t.Errorf("a long answer: %v", err)
	}
}

func FuzzDecode(f *testing.F) {
	f.Add([]byte{0xa2, 0x01, 0x02, 0x61, 'a', 0x82, 0x40, 0x60})
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _, _ = decode(data, 0)
	})
}
