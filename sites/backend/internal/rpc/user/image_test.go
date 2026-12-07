// ports: none, new in the Go backend (user.updateProfileImage has no TS test; its rules are in routers/user.ts)
package user_test

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"image"
	"image/jpeg"
	"image/png"
	"strings"
	"testing"

	"connectrpc.com/connect"

	queryv1 "github.com/DataScience-GT/query/sites/backend/internal/gen/query/v1"
	"github.com/DataScience-GT/query/sites/backend/internal/rpc/rpctest"
)

func dataURI(kind string, b []byte) string {
	return "data:image/" + kind + ";base64," + base64.StdEncoding.EncodeToString(b)
}

func encoded(t *testing.T, kind string, width, height int) string {
	t.Helper()
	var buf bytes.Buffer
	var err error
	if kind == "png" {
		err = png.Encode(&buf, image.NewRGBA(image.Rect(0, 0, width, height)))
	} else {
		err = jpeg.Encode(&buf, image.NewRGBA(image.Rect(0, 0, width, height)), nil)
	}
	if err != nil {
		t.Fatal(err)
	}
	return dataURI(kind, buf.Bytes())
}

// webp is a VP8L header of the size, enough for the reader.
func webp(width, height uint32) string {
	b := make([]byte, 25)
	copy(b, "RIFF")
	copy(b[8:], "WEBPVP8L")
	b[16], b[20] = 5, 0x2f
	binary.LittleEndian.PutUint32(b[21:], (width-1)|(height-1)<<14)
	return dataURI("webp", b)
}

func (r *rig) setImage(t *testing.T, id, uri string) error {
	t.Helper()
	_, err := r.as(id).UpdateProfileImage(t.Context(), connect.NewRequest(&queryv1.UserServiceUpdateProfileImageRequest{Base64Image: uri}))
	return err
}

func TestUpdateProfileImageStoresAPictureOfAnAllowedType(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "u1")
	for name, uri := range map[string]string{
		"png":       encoded(t, "png", 64, 48),
		"jpeg":      encoded(t, "jpeg", 64, 48),
		"webp":      webp(64, 48),
		"2000x2000": encoded(t, "png", 2000, 2000),
	} {
		if err := r.setImage(t, "u1", uri); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if s := r.stored(t, "u1"); s.image == nil || *s.image != uri {
			t.Errorf("%s: stored image differs", name)
		}
	}
}

func TestUpdateProfileImageRefusesWhatIsNotAPictureOfAnAllowedType(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "u1")
	for name, uri := range map[string]string{
		"a gif":              "data:image/gif;base64,R0lGODlhAQABAAAAACw=",
		"a plain URL":        "https://example.com/a.png",
		"an svg":             "data:image/svg+xml;base64,PHN2Zy8+",
		"no payload":         "data:image/png;base64,",
		"text after padding": "data:image/png;base64,AAAA=A",
	} {
		invalid(t, name, r.setImage(t, "u1", uri), "Invalid image format")
	}
	// The pattern says what the bytes may be called. The header says what they are.
	for name, uri := range map[string]string{
		"a zero-sized PNG":    dataURI("png", pngHeader(0, 10)),
		"a truncated PNG":     dataURI("png", pngHeader(8, 8)[:20]),
		"text named a WebP":   dataURI("webp", []byte("not an image at all, only text")),
		"an empty-ish buffer": "data:image/png;base64,AA==",
	} {
		rpctest.Refused(t, name, r.setImage(t, "u1", uri), connect.CodeInvalidArgument, "Invalid image dimensions. File may be corrupt.")
	}
	if s := r.stored(t, "u1"); s.image != nil {
		t.Errorf("stored %q", *s.image)
	}
}

func TestUpdateProfileImageRefusesAPictureOverTwoThousandPixels(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "u1")
	const message = "Image dimensions exceed the maximum allowed size of 2000x2000 pixels."
	for name, uri := range map[string]string{
		"a wide PNG":  dataURI("png", pngHeader(2001, 10)),
		"a tall PNG":  dataURI("png", pngHeader(10, 2001)),
		"a huge WebP": webp(16384, 16384),
	} {
		rpctest.Refused(t, name, r.setImage(t, "u1", uri), connect.CodeInvalidArgument, message)
	}
}

// The upload guard refuses a body over 2 MiB before the request is read for rules,
// and the schema's own limit on the data URI says the same for a body that fits.
func TestUpdateProfileImageRefusesMoreThanTwoMebibytes(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	r.signedUp(t, "u1")
	uri := "data:image/png;base64," + strings.Repeat("A", 2*1024*1024)
	rpctest.Refused(t, "too big", r.setImage(t, "u1", uri), connect.CodeResourceExhausted, "Image payload is too large (>2MB)")
}

func TestUpdateProfileImageRefusesAnAnonymousCaller(t *testing.T) {
	t.Parallel()
	r := newRig(t)
	rpctest.Refused(t, "anonymous", r.setImage(t, "", encoded(t, "png", 8, 8)), connect.CodeUnauthenticated, "Not authenticated")
}
