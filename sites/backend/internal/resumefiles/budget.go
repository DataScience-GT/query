package resumefiles

import (
	"bytes"
	"compress/zlib"
	"context"
	"errors"
	"io"
)

// maxInflatedBytes caps the Flate output of every stream in one file together.
// pdfcpu bounds each stream, and its cumulative budget has a 1 GiB floor that
// no option lowers, so many sub-limit object streams in a 2MB file could still
// outgrow the instance. A real resume inflates to a few MB.
const maxInflatedBytes = 64 << 20

var errBudget = errors.New("resume: inflate budget spent")

// meter is the input the inflater may read, over all streams of one file: each
// `stream` keyword starts a reader that runs to the end of its Flate data, so a
// file built to nest them would otherwise make the pass quadratic. It also stops
// when the request is over.
type meter struct {
	r    *bytes.Reader
	ctx  context.Context
	left int64
}

func (m *meter) spend(n int64) error {
	if m.left -= n; m.left < 0 {
		return errBudget
	}
	return m.ctx.Err()
}

func (m *meter) Read(p []byte) (int, error) {
	n, err := m.r.Read(p)
	if err == nil {
		err = m.spend(int64(n))
	}
	return n, err
}

// ReadByte makes zlib read the stream as it is, with no buffer ahead of it.
func (m *meter) ReadByte() (byte, error) {
	c, err := m.r.ReadByte()
	if err == nil {
		err = m.spend(1)
	}
	return c, err
}

// withinBudget reports whether the file may go to pdfcpu: nothing in it hides
// what a parse would inflate, and the Flate streams it holds inflate to at most
// maxInflatedBytes together. Flate ends itself, so no /Length is trusted.
func withinBudget(ctx context.Context, b []byte) bool {
	if !filtersAreMeterable(b) {
		return false
	}
	out := int64(maxInflatedBytes)
	in := &meter{ctx: ctx, left: 2 * int64(len(b))}
	kw := []byte("stream")
	for off := 0; ; {
		i := bytes.Index(b[off:], kw)
		if i < 0 {
			return true
		}
		off += i + len(kw)
		rest := bytes.TrimLeft(b[off:], " ")
		rest = bytes.TrimPrefix(bytes.TrimPrefix(rest, []byte("\r")), []byte("\n"))
		in.r = bytes.NewReader(rest)
		zr, err := zlib.NewReader(in)
		if err != nil {
			if errors.Is(err, errBudget) || ctx.Err() != nil {
				return false
			}
			continue
		}
		n, err := io.Copy(io.Discard, io.LimitReader(zr, out+1))
		if errors.Is(err, errBudget) || ctx.Err() != nil {
			return false
		}
		if out -= n; out < 0 {
			return false
		}
	}
}

// filtersAreMeterable is false for a file that names /Encrypt, which hides its
// streams from the pass above until pdfcpu opens them with the empty password,
// and for a /Filter the pass cannot count. Only Flate inflates in proportion to
// its input beyond what pdfcpu bounds for itself, so it may appear once and
// first; the image codecs pass through. LZW, RunLength, ASCII85, ASCIIHex and
// Crypt are refused, and so is a /Filter that is an indirect reference.
func filtersAreMeterable(b []byte) bool {
	for i := 0; i < len(b); i++ {
		if b[i] != '/' {
			continue
		}
		name, end := pdfName(b, i+1)
		switch name {
		case "Encrypt":
			return false
		case "Filter":
			if !filterOK(b, end) {
				return false
			}
		}
		i = max(i, end-1)
	}
	return true
}

var passThrough = map[string]bool{"DCTDecode": true, "JPXDecode": true, "JBIG2Decode": true, "CCITTFaxDecode": true}

// filterOK reads the value of a /Filter entry that starts at b[at:].
func filterOK(b []byte, at int) bool {
	at = skipBlank(b, at)
	if at >= len(b) {
		return true
	}
	switch b[at] {
	case '/':
		name, _ := pdfName(b, at+1)
		return name == "FlateDecode" || passThrough[name]
	case '[':
		flate := false
		for at++; ; {
			if at = skipBlank(b, at); at >= len(b) || b[at] == ']' {
				return true
			}
			if b[at] != '/' {
				return false
			}
			name, end := pdfName(b, at+1)
			switch {
			case name == "FlateDecode" && !flate:
				flate = true
			case !passThrough[name]:
				return false
			}
			at = end
		}
	case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
		return false
	}
	return true
}

func skipBlank(b []byte, at int) int {
	for at < len(b) && (b[at] <= ' ') {
		at++
	}
	return at
}

// pdfName is the name that starts at b[at:], after its slash, with #xx escapes
// decoded, and where it ends.
func pdfName(b []byte, at int) (string, int) {
	var out []byte
	for at < len(b) {
		c := b[at]
		if c <= ' ' || bytes.IndexByte([]byte("()<>[]{}/%"), c) >= 0 {
			break
		}
		if c == '#' && at+2 < len(b) {
			if hi, lo := unhex(b[at+1]), unhex(b[at+2]); hi >= 0 && lo >= 0 {
				out = append(out, byte(hi<<4|lo))
				at += 3
				continue
			}
		}
		out = append(out, c)
		at++
	}
	return string(out), at
}

func unhex(c byte) int {
	switch {
	case c >= '0' && c <= '9':
		return int(c - '0')
	case c >= 'a' && c <= 'f':
		return int(c-'a') + 10
	case c >= 'A' && c <= 'F':
		return int(c-'A') + 10
	}
	return -1
}
