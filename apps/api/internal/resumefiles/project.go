package resumefiles

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"strings"
)

// The resumes of project applications share the bucket but not the resume book:
// they have their own prefix, and initiative_application holds their keys.

const dataURLPrefix = "data:application/pdf;base64,"

// NewProjectKey names a new object. It is random, so it holds no text from the
// caller and a new upload never overwrites an older one.
func NewProjectKey() string { return "project-resumes/" + rand.Text() + ".pdf" }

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
