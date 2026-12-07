package user

import "encoding/binary"

// imageSize is the pixel size an image header declares.
type imageSize struct{ width, height uint32 }

// readImageSize is the size of a PNG, JPEG or WebP, read from its header, or false
// when the bytes are none of those or the header is cut short or declares no
// pixels. It understands only these three: `image-size` through 2.0.2 loops
// forever on crafted ICNS, JXL and HEIF buffers and has no patched release, and
// these are the types the data URI check admits. Anything else is corrupt, not
// "try the next format".
func readImageSize(b []byte) (imageSize, bool) {
	for _, read := range []func([]byte) (imageSize, bool){pngSize, jpegSize, webpSize} {
		if size, ok := read(b); ok {
			return size, true
		}
	}
	return imageSize{}, false
}

func sized(width, height uint32) (imageSize, bool) {
	return imageSize{width, height}, width > 0 && height > 0
}

func pngSize(b []byte) (imageSize, bool) {
	if len(b) < 24 || string(b[:8]) != "\x89PNG\r\n\x1a\n" || ascii(b[12:16]) != "IHDR" {
		return imageSize{}, false
	}
	return sized(binary.BigEndian.Uint32(b[16:]), binary.BigEndian.Uint32(b[20:]))
}

func jpegSize(b []byte) (imageSize, bool) {
	if len(b) < 4 || b[0] != 0xff || b[1] != 0xd8 {
		return imageSize{}, false
	}
	for offset := 2; offset+3 < len(b); {
		if b[offset] != 0xff {
			return imageSize{}, false
		}
		for offset < len(b) && b[offset] == 0xff {
			offset++
		}
		if offset >= len(b) {
			return imageSize{}, false
		}
		marker := b[offset]
		offset++

		// Standalone markers have no length: RST0 to RST7, SOI, EOI and TEM.
		if marker == 0xd8 || marker == 0xd9 || marker == 0x01 || (marker >= 0xd0 && marker <= 0xd7) {
			if marker == 0xd9 {
				return imageSize{}, false
			}
			continue
		}

		if offset+1 >= len(b) {
			return imageSize{}, false
		}
		length := int(binary.BigEndian.Uint16(b[offset:]))
		if length < 2 || offset+length > len(b) {
			return imageSize{}, false
		}
		// SOF0 to SOF3, SOF5 to SOF7, SOF9 to SOF11 and SOF13 to SOF15 carry the
		// frame size.
		if (marker >= 0xc0 && marker <= 0xc3) || (marker >= 0xc5 && marker <= 0xc7) ||
			(marker >= 0xc9 && marker <= 0xcb) || (marker >= 0xcd && marker <= 0xcf) {
			if length < 7 || offset+6 >= len(b) {
				return imageSize{}, false
			}
			return sized(uint32(binary.BigEndian.Uint16(b[offset+5:])), uint32(binary.BigEndian.Uint16(b[offset+3:])))
		}
		offset += length
	}
	return imageSize{}, false
}

func webpSize(b []byte) (imageSize, bool) {
	if len(b) < 20 || ascii(b[:4]) != "RIFF" || ascii(b[8:12]) != "WEBP" {
		return imageSize{}, false
	}
	chunk, payload := binary.LittleEndian.Uint32(b[16:]), b[20:]
	switch ascii(b[12:16]) {
	case "VP8X":
		// One byte of flags, three reserved, then width-1 and height-1 in three bytes each.
		if chunk < 10 || len(payload) < 10 {
			return imageSize{}, false
		}
		return sized(uint24(payload[4:])+1, uint24(payload[7:])+1)
	case "VP8L":
		// The signature 0x2f, then width-1 and height-1 in 14 bits each.
		if chunk < 5 || len(payload) < 5 || payload[0] != 0x2f {
			return imageSize{}, false
		}
		bits := binary.LittleEndian.Uint32(payload[1:])
		return sized(bits&0x3fff+1, (bits>>14)&0x3fff+1)
	case "VP8 ":
		// A three-byte frame tag, the signature 9d 01 2a, then 16 bits each of which 14 are used.
		if chunk < 10 || len(payload) < 10 || payload[3] != 0x9d || payload[4] != 0x01 || payload[5] != 0x2a {
			return imageSize{}, false
		}
		return sized(uint32(binary.LittleEndian.Uint16(payload[6:]))&0x3fff, uint32(binary.LittleEndian.Uint16(payload[8:]))&0x3fff)
	}
	return imageSize{}, false
}

// ascii is buf.toString("ascii"), which drops the top bit of each byte, so a
// header whose tag byte is 0xc9 still reads as "I".
func ascii(b []byte) string {
	out := make([]byte, len(b))
	for i, c := range b {
		out[i] = c & 0x7f
	}
	return string(out)
}

func uint24(b []byte) uint32 { return uint32(b[0]) | uint32(b[1])<<8 | uint32(b[2])<<16 }
