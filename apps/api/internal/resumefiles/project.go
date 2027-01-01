package resumefiles

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"strings"
	"time"
)

// The resumes of project applications share the bucket but not the resume book:
// they have their own prefix, and initiative_application holds their keys.

const dataURLPrefix = "data:application/pdf;base64,"

// NewProjectKey names a new object. It is random, so it holds no text from the
// caller and a new upload never overwrites an older one.
func NewProjectKey() string { return "project-resumes/" + rand.Text() + ".pdf" }

// Deleter is the part of a Store that removes objects.
type Deleter interface {
	Delete(ctx context.Context, key string) error
}

// DeleteProjectKey deletes a project object, trying a few times so that one bad
// moment does not keep a PDF for good. Only for these keys: a resume book key is
// used again, and a late retry could delete a newer upload.
func DeleteProjectKey(ctx context.Context, files Deleter, key string) error {
	for wait := 100 * time.Millisecond; ; wait *= 2 {
		err := files.Delete(ctx, key)
		if err == nil || wait > 400*time.Millisecond {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(wait):
		}
	}
}

// DataURL is pdf as the data URI the project calls speak.
func DataURL(pdf []byte) string { return dataURLPrefix + base64.StdEncoding.EncodeToString(pdf) }

// FromDataURL is the PDF inside a data URI, and false when there is none. It is
// as relaxed as Buffer.from(s, "base64") about padding and a stray last character.
func FromDataURL(s string) ([]byte, bool) {
	payload, found := strings.CutPrefix(s, dataURLPrefix)
	payload = strings.TrimRight(payload, "=")
	if len(payload)%4 == 1 {
		payload = payload[:len(payload)-1]
	}
	pdf, err := base64.RawStdEncoding.DecodeString(payload)
	return pdf, found && err == nil && bytes.HasPrefix(pdf, []byte("%PDF-"))
}
