package resumefiles

import (
	"bytes"
	"context"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/pdfcpu/pdfcpu/pkg/api"
	"github.com/pdfcpu/pdfcpu/pkg/pdfcpu/model"

	"github.com/DataScience-GT/query/apps/api/internal/jstext"
)

// MaxResumeBytes is the per-file cap. A Word or LaTeX resume runs 100-500KB, so
// 2MB passes every real one; files that need more are scans, which read badly
// through an applicant tracker.
const MaxResumeBytes = 2 * 1024 * 1024

// looksLikePdf: the extension is not evidence; the first five bytes are.
func looksLikePdf(b []byte) bool { return len(b) > 5 && bytes.HasPrefix(b, []byte("%PDF-")) }

// parseSlots bounds how many uploads are parsed at once: a PDF parse is the one
// step that allocates in proportion to the file's contents, not its size.
var parseSlots = make(chan struct{}, 2)

// readable parses the file with pdfcpu in relaxed mode, as the TypeScript route
// loaded it in pdf-lib: it refuses truncated and garbage files and tolerates the
// quirks real exporters leave. The 2MB cap has already applied, but a compressed
// stream can inflate a thousandfold, so the limits below bound what a parse may
// allocate, and at most two run at once. The configuration is stateless, so
// nothing is read from or written to disk.
func readable(ctx context.Context, b []byte) bool {
	select {
	case parseSlots <- struct{}{}:
		defer func() { <-parseSlots }()
	case <-ctx.Done():
		return false
	}
	if !withinBudget(ctx, b) {
		return false
	}
	conf := model.NewStatelessConfiguration()
	conf.ValidationMode = model.ValidationRelaxed
	conf.Limits.MaxInputBytes = MaxResumeBytes
	conf.Limits.MaxStreamBytes = MaxResumeBytes
	conf.Limits.MaxDecodeBytes = 8 << 20
	conf.Limits.MaxImageBytes = 32 << 20
	conf.Limits.MaxObjectCount = 100_000
	conf.Limits.MaxXRefEntries = 100_000
	return api.Validate(ctx, bytes.NewReader(b), conf, nil) == nil
}

// storageKey is deterministic, so a replacement overwrites rather than orphaning
// the old object. The id is a session's user id, never request text.
func storageKey(userID string) string { return "resumes/" + userID + ".pdf" }

// decodeStoredFileName is decodeURIComponent, which leaves a name it cannot decode as it is.
func decodeStoredFileName(name string) string {
	decoded, err := url.PathUnescape(name)
	if err != nil || !utf8.ValidString(decoded) {
		return name
	}
	return decoded
}

// utf16Prefix is s.slice(0, n): n UTF-16 units, as JavaScript counted.
func utf16Prefix(s string, n int) string {
	units := utf16.Encode([]rune(s))
	if len(units) <= n {
		return s
	}
	// A cut through a surrogate pair leaves half of it, which is no text.
	return strings.TrimSuffix(string(utf16.Decode(units[:n])), "�")
}

// uploadedFileName is the original filename from x-resume-filename, stored decoded
// so the settings page can render it. Only its first line counts.
func uploadedFileName(header string) string {
	if header == "" {
		return "resume.pdf"
	}
	line, _, _ := strings.Cut(strings.NewReplacer("\r", "\n").Replace(header), "\n")
	if name := utf16Prefix(jstext.Trim(decodeStoredFileName(line)), 255); name != "" {
		return name
	}
	return "resume.pdf"
}

var unsafeName = regexp.MustCompile(`[^\p{L}\p{N} .-]`)

// resumeFileName is `Ada Lovelace.pdf`, from the name on file: an uploaded
// filename is attacker-controlled text heading for a Content-Disposition header
// and for a path inside a ZIP that thousands of people will extract.
func resumeFileName(name string) string {
	safe := jstext.Trim(utf16Prefix(jstext.Trim(unsafeName.ReplaceAllString(name, "")), 80))
	if safe == "" {
		safe = "resume"
	}
	return safe + ".pdf"
}

// encodeURIComponent leaves A-Z a-z 0-9 - _ . ! ~ * ' ( ) and escapes the rest.
func encodeURIComponent(s string) string {
	var b strings.Builder
	for _, c := range []byte(s) {
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("-_.!~*'()", c) >= 0 {
			b.WriteByte(c)
		} else {
			fmt.Fprintf(&b, "%%%02X", c)
		}
	}
	return b.String()
}

// contentDisposition is RFC 5987, so a Unicode display name survives.
func contentDisposition(displayName string) string {
	name := resumeFileName(displayName)
	var ascii strings.Builder
	for _, r := range name {
		if r < 0x20 || r > 0x7e {
			r = '_'
		}
		ascii.WriteRune(r)
	}
	return fmt.Sprintf(`inline; filename="%s"; filename*=UTF-8''%s`, ascii.String(), encodeURIComponent(name))
}

// uniqueZipName gives two people called Chen `Chen.pdf` and `Chen (2).pdf` rather
// than one silently overwriting the other on extract.
func uniqueZipName(taken map[string]bool, displayName string) string {
	base := strings.TrimSuffix(resumeFileName(displayName), ".pdf")
	candidate := base + ".pdf"
	for n := 2; taken[strings.ToLower(candidate)]; n++ {
		candidate = fmt.Sprintf("%s (%d).pdf", base, n)
	}
	taken[strings.ToLower(candidate)] = true
	return candidate
}

// csvCell is one CSV cell, safe to open in a spreadsheet, by the rule of
// apps/web/lib/csv.ts. A leading = + - @, even after white space, or a leading
// tab, CR or LF, can make Excel evaluate the cell as a formula; an apostrophe
// keeps it text.
func csvCell(s string) string {
	start := strings.TrimLeftFunc(s, jstext.IsSpace)
	if (start != "" && strings.IndexByte("=+-@", start[0]) >= 0) || (s != "" && strings.IndexByte("\t\r\n", s[0]) >= 0) {
		s = "'" + s
	}
	if strings.ContainsAny(s, "\",\r\n") {
		return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
	}
	return s
}
