package resumefiles

import (
	"strings"
	"testing"
)

func TestFromDataURL(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		uri, pdf string
		ok       bool
	}{
		"padded":           {"data:application/pdf;base64,JVBERi0=", "%PDF-", true},
		"unpadded":         {"data:application/pdf;base64,JVBERi0", "%PDF-", true},
		"stray character":  {"data:application/pdf;base64,JVBERi0xLjQKJ", "%PDF-1.4\n", true},
		"not a pdf":        {"data:application/pdf;base64,SGVsbG8gd29ybGQ=", "", false},
		"short of the tag": {"data:application/pdf;base64,JVBERi", "", false},
		"nothing":          {"data:application/pdf;base64,", "", false},
		"another type":     {"data:image/png;base64,JVBERi0=", "", false},
		"no data uri":      {"JVBERi0=", "", false},
	} {
		pdf, ok := FromDataURL(tc.uri)
		if ok != tc.ok || (ok && string(pdf) != tc.pdf) {
			t.Errorf("%s: %q, %v", name, pdf, ok)
		}
	}
	const uri = "data:application/pdf;base64,JVBERi0xLjQK"
	if pdf, ok := FromDataURL(uri); !ok || DataURL(pdf) != uri {
		t.Errorf("round trip of %q", uri)
	}
}

// The resume book reads and deletes only member_resume's keys, under resumes/.
func TestProjectKeysStayClearOfTheResumeBook(t *testing.T) {
	t.Parallel()
	a, b := NewProjectKey(), NewProjectKey()
	if a == b || !strings.HasPrefix(a, "project-resumes/") || strings.HasPrefix(a, "resumes/") || !strings.HasSuffix(a, ".pdf") {
		t.Errorf("keys %q %q", a, b)
	}
}
