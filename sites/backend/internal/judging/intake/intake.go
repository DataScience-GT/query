// Package intake gets projects into judging and keeps their shape in order: the
// challenge tree, the Devpost and portal imports, the late-push check of each
// project's GitHub repo, and the organiser's resets. It ports
// packages/api/src/services/judging/{challenges,devpost,import,repo-check,resets}.ts
// and the domain halves of the judging.admin repo-check and room-archive procedures.
//
// Errors a caller may read come from rpc.Refuse with the code the tRPC error had.
// A function that takes a judging.DB begins its own transaction; one that takes a
// dbq.DBTX works on the caller's transaction or on the pool alike.
package intake

import (
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/collate"
	"golang.org/x/text/language"

	"github.com/DataScience-GT/query/sites/backend/internal/jstext"
)

// The text rules below are JavaScript's, because the rows the TypeScript service
// wrote were made with them and a re-import must find those rows again.

// lower is s.toLowerCase(): full Unicode lower-casing, final sigma included, which
// strings.ToLower is not.
func lower(s string) string {
	if isASCII(s) {
		return strings.ToLower(s)
	}
	return cases.Lower(language.Und).String(s)
}

func isASCII(s string) bool {
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			return false
		}
	}
	return true
}

// isSpace is what JavaScript's \s and trim() call white space: not unicode.IsSpace,
// which keeps U+FEFF out and lets U+0085 in.
func isSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return 0x2000 <= r && r <= 0x200A
}

// utf16Len is s.length: UTF-16 code units, so an emoji counts two.
func utf16Len(s string) int {
	n := utf8.RuneCountInString(s)
	for _, r := range s {
		if r >= 0x10000 {
			n++
		}
	}
	return n
}

// localeComparer is a.localeCompare(b), the order the judging pages sort labels
// in, as -1, 0 or 1. The collator is not safe to share between goroutines, so each
// caller builds its own.
func localeComparer() func(a, b string) int { return collate.New(language.Und).CompareString }

func sortLocale(labels []string) { slices.SortStableFunc(labels, localeComparer()) }

var decimal = regexp.MustCompile(`^[+-]?(\d+\.?\d*|\.\d+)([eE][+-]?\d+)?$`)

// jsNumber is Number(s): NaN for what JavaScript would not read as a number, 0 for
// a blank. "0x10", "1e1" and "+5" are numbers too.
func jsNumber(s string) float64 {
	s = jstext.Trim(s)
	switch s {
	case "":
		return 0
	case "Infinity", "+Infinity":
		return math.Inf(1)
	case "-Infinity":
		return math.Inf(-1)
	}
	if len(s) > 2 && s[0] == '0' {
		base := map[byte]int{'x': 16, 'X': 16, 'o': 8, 'O': 8, 'b': 2, 'B': 2}[s[1]]
		if base != 0 {
			n, err := strconv.ParseUint(s[2:], base, 64)
			if err != nil {
				return math.NaN()
			}
			return float64(n)
		}
	}
	if !decimal.MatchString(s) {
		return math.NaN()
	}
	f, _ := strconv.ParseFloat(s, 64) // out of range is ±Inf, as in JavaScript
	return f
}

// isInteger is Number.isInteger.
func isInteger(f float64) bool { return !math.IsInf(f, 0) && !math.IsNaN(f) && f == math.Trunc(f) }

// formatNumber is `${f}` for a whole number: JavaScript writes 1e21 and up with an
// exponent.
func formatNumber(f float64) string {
	if f >= 1e21 {
		return strconv.FormatFloat(f, 'e', -1, 64)
	}
	return strconv.FormatFloat(f, 'f', -1, 64)
}

// nonNil is s, or an empty list for nil, so a column that must not be null never is.
func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// isoString is date.toISOString().
func isoString(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }
