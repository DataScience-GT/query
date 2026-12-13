// ports: packages/api/src/.internal-tests/attendee-where.test.ts
package hackathonadmin

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"github.com/DataScience-GT/query/apps/api/internal/jstext"
)

// The server trims a school with edgeWhitespace; the roster's dropdown trims the
// labels it gets back with String.prototype.trim. A character in one set and not
// the other makes a college that lists as one option but filters into another, and
// no database test sees it unless it uses that exact character.
func TestEdgeWhitespaceIsExactlyWhatTrimStrips(t *testing.T) {
	t.Parallel()
	edge := regexp.MustCompile("^" + strings.TrimSuffix(edgeWhitespace, "+") + "$")
	var disagree []string
	for code := rune(0); code <= 0xFFFF; code++ {
		if code >= 0xD800 && code <= 0xDFFF {
			continue // A lone surrogate is not a Go string, and trim() keeps it.
		}
		ch := string(code)
		if edge.MatchString(ch) != (jstext.Trim(ch) == "") {
			disagree = append(disagree, fmt.Sprintf("U+%04x", code))
		}
	}
	if len(disagree) > 0 {
		t.Errorf("edgeWhitespace and trim() disagree on %v", disagree)
	}
}
