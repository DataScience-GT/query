// ports: packages/api/src/services/image-dimensions.test.ts
package user_test

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"testing"

	"github.com/DataScience-GT/query/sites/backend/internal/rpc/user"
)

type imageSize struct{ width, height uint32 }

func pngHeader(width, height uint32) []byte {
	b := make([]byte, 24)
	copy(b, "\x89PNG\r\n\x1a\n")
	binary.BigEndian.PutUint32(b[8:], 13)
	copy(b[12:], "IHDR")
	binary.BigEndian.PutUint32(b[16:], width)
	binary.BigEndian.PutUint32(b[20:], height)
	return b
}

func jpegHeader(width, height uint16) []byte {
	// SOI, then a SOF0 marker and its 11-byte, length-inclusive segment.
	b := make([]byte, 15)
	b[0], b[1], b[2], b[3] = 0xff, 0xd8, 0xff, 0xc0
	binary.BigEndian.PutUint16(b[4:], 11)
	b[6] = 8
	binary.BigEndian.PutUint16(b[7:], height)
	binary.BigEndian.PutUint16(b[9:], width)
	b[11] = 1
	return b
}

func webpHeader(width, height uint32) []byte {
	b := make([]byte, 30)
	copy(b, "RIFF")
	binary.LittleEndian.PutUint32(b[4:], 22)
	copy(b[8:], "WEBPVP8X")
	binary.LittleEndian.PutUint32(b[16:], 10)
	for at, v := range map[int]uint32{24: width - 1, 27: height - 1} {
		var le [4]byte
		binary.LittleEndian.PutUint32(le[:], v)
		copy(b[at:], le[:3])
	}
	return b
}

func TestReadImageSize(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		in   []byte
		want imageSize
	}{
		"PNG IHDR width and height":  {pngHeader(640, 480), imageSize{640, 480}},
		"JPEG SOF0 width and height": {jpegHeader(32, 16), imageSize{32, 16}},
		"WebP VP8X canvas size":      {webpHeader(200, 100), imageSize{200, 100}},
	} {
		if w, h, ok := user.ReadImageSize(c.in); !ok || (imageSize{w, h}) != c.want {
			t.Errorf("%s: got %dx%d, %v; want %v", name, w, h, ok, c.want)
		}
	}
}

func TestReadImageSizeRefusesZeroSizedAndTruncatedBuffersInsteadOfLooping(t *testing.T) {
	t.Parallel()
	jxlish := make([]byte, 32)
	copy(jxlish[4:], "JXL ")
	for name, in := range map[string][]byte{
		"a PNG of no width": pngHeader(0, 10),
		"icns":              []byte("icns"),
		"nothing":           {},
		// A zero-size JXL or HEIF box used to hang image-size. We never parse those.
		"a JXL box": jxlish,
	} {
		if w, h, ok := user.ReadImageSize(in); ok {
			t.Errorf("%s: read %dx%d", name, w, h)
		}
	}
}

// ports: none, new in the Go backend. images.json holds buffers and what the
// TypeScript reader made of each: valid headers, every truncation of them, byte
// changes and noise. It was generated from readImageDimensions in
// packages/api/src/services/image-dimensions.ts at commit e573fd9d, by
// testdata/gen-images.mjs, which lives in that commit only.
func TestReadImageSizeMatchesTypeScript(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/images.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Hex  string
		Size *struct{ Width, Height uint32 }
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases {
		b, err := hex.DecodeString(c.Hex)
		if err != nil {
			t.Fatal(err)
		}
		w, h, ok := user.ReadImageSize(b)
		if ok != (c.Size != nil) || (ok && (w != c.Size.Width || h != c.Size.Height)) {
			t.Errorf("readImageSize(%s) = %dx%d, %v; TypeScript: %+v", c.Hex, w, h, ok, c.Size)
		}
	}
}

// ports: none, new in the Go backend (Buffer.from(s, "base64") is lenient)
func TestDecodeBase64IsAsLenientAsNodes(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"aGk=": "hi", "aGk": "hi", "aA==": "h", "aA": "h", "aGVsbG8=": "hello", "aGVsbG8": "hello",
		// A lone final character carries no whole byte.
		"aGVsbG8gA": "hello ", "A": "",
		// Bits past the last whole byte are ignored.
		"aB==": "h",
	} {
		if got := user.DecodeBase64(in); !bytes.Equal(got, []byte(want)) {
			t.Errorf("decodeBase64(%q) = %q, want %q", in, got, want)
		}
	}
}
