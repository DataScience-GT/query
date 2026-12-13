// Package guard refuses input that could do harm where it would be used, and
// records what it refused.
package guard

import (
	"html"
	"strings"
)

// dangerousTags are the tag names that could execute if they reached an HTML
// sink, by their first letter.
var dangerousTags = func() (byInitial [26][]string) {
	for _, tag := range [...]string{
		"script", "iframe", "object", "embed", "link", "meta", "base", "svg", "math",
		"style", "form", "input", "button", "img", "video", "audio", "source", "track",
		"template", "noscript", "textarea", "xmp", "frame", "frameset", "applet",
	} {
		byInitial[tag[0]-'a'] = append(byInitial[tag[0]-'a'], tag)
	}
	return byInitial
}()

// dangerous reports whether s could execute at an HTML sink. The bar is "could
// this execute somewhere", not "looks like HTML", so prose such as
// "loss<threshold, then retrains" and `vector<int>` is not dangerous.
//
// A `javascript:` scheme counts as plain text, and so does a dangerous tag or an
// inline handler such as onerror= inside a tag. Tags and handlers are found by
// walking `<` to `>`, not with a pattern: the old patterns were polynomial in
// the input and a hackathon-sized payload stalled the instance. This scan is
// linear in the length of s. Letters are folded the way an HTML parser folds
// them, ASCII only.
func dangerous(s string) bool {
	if !hasAny(s) {
		return false
	}
	if hasScheme(s) {
		return true
	}
	lt := strings.IndexByte(s, '<')
	var h scan
	for i := lt; i >= 0 && i < len(s); {
		if hasTag(s, i) {
			return true
		}
		if i+1 < len(s) && isLetter(s[i+1]) && h.handlerIn(s, i) {
			return true
		}
		next := strings.IndexByte(s[i+1:], '<')
		if next < 0 {
			break
		}
		i += 1 + next
	}
	return false
}

// hasAny reports whether s has a `<`, a `:` or a `&` (a character reference can
// spell the colon), which nothing below can fire
// without. Most of every payload has neither. It looks for both in each chunk
// before the next, so that a large string is read from memory once.
func hasAny(s string) bool {
	const chunk = 32 << 10
	for len(s) > 0 {
		c := s[:min(chunk, len(s))]
		if strings.IndexByte(c, '<') >= 0 || strings.IndexByte(c, ':') >= 0 || strings.IndexByte(c, '&') >= 0 {
			return true
		}
		s = s[len(c):]
	}
	return false
}

// hasScheme reports whether s has "javascript:" in any case.
func hasScheme(s string) bool {
	// A URL parser drops tabs and newlines, so "java\tscript:" is javascript:, and
	// an HTML parser reads "javascript&#58;" as javascript: before it does.
	if strings.ContainsAny(s, "&\t\n\r") {
		s = strings.NewReplacer("\t", "", "\n", "", "\r", "").Replace(html.UnescapeString(s))
	}
	for i := 0; i < len(s); {
		colon := strings.IndexByte(s[i:], ':')
		if colon < 0 {
			return false
		}
		i += colon
		if i >= len("javascript") && hasPrefixFold(s[i-len("javascript"):], "javascript") {
			return true
		}
		i++
	}
	return false
}

// hasTag reports whether the `<` at s[at] opens or closes a dangerous tag: the
// name follows any white space and a slash, and ends at a name boundary.
func hasTag(s string, at int) bool {
	j := skipSpace(s, at+1)
	if j < len(s) && s[j] == '/' {
		j = skipSpace(s, j+1)
	}
	if j >= len(s) || !isLetter(s[j]) {
		return false
	}
	for _, tag := range dangerousTags[s[j]|0x20-'a'] {
		if hasPrefixFold(s[j:], tag) && nameBoundary(s, j+len(tag)) {
			return true
		}
	}
	return false
}

// scan finds inline handlers in the tags of one string, remembering where it has
// looked so that the tags of the whole string cost one pass.
type scan struct {
	// gt is the first `>` after the last tag, and gtKnown says it was looked for.
	gt      int
	gtKnown bool
	// onAt and eqAt are the first handler after the last tag: where its "on"
	// starts and where its "=" is. A negative onAt is no handler left.
	onAt, eqAt int
	onKnown    bool
}

// handlerIn reports whether the tag that opens at s[at] has a handler: "on", a
// name of letters, optional white space and "=". The tag ends at its `>`, or, with
// no `>`, 2048 bytes on.
func (h *scan) handlerIn(s string, at int) bool {
	if !h.gtKnown || (h.gt >= 0 && h.gt <= at) {
		h.gt, h.gtKnown = strings.IndexByte(s[at+1:], '>'), true
		if h.gt >= 0 {
			h.gt += at + 1
		}
	}
	end := h.gt
	if end < 0 {
		end = min(len(s), at+2048)
	}
	// Handlers are disjoint and in order, so the first one after this tag ends
	// first: if it does not fit before end, no later one does either.
	if !h.onKnown || (h.onAt >= 0 && h.onAt <= at) {
		h.onAt, h.eqAt = nextHandler(s, at+1)
		h.onKnown = true
	}
	return h.onAt >= 0 && h.eqAt < end
}

// nextHandler is the first handler that starts at or after from, as the index of
// its "on" and of its "=", or -1, -1. It looks for each "=" and reads back from it.
func nextHandler(s string, from int) (on, eq int) {
	for i := from; i < len(s); i++ {
		k := strings.IndexByte(s[i:], '=')
		if k < 0 {
			break
		}
		eq = i + k
		if on = handlerBefore(s, eq); on >= from {
			return on, eq
		}
		i = eq
	}
	return -1, -1
}

// handlerBefore is where the handler that ends at the "=" of s[eq] starts, or -1.
// A handler is "on", one to 32 letters and white space before the "=", and no
// word character may precede the "on".
func handlerBefore(s string, eq int) int {
	end := eq
	for end > 0 && isSpace(s[end-1]) {
		end--
	}
	start := end
	for start > 0 && end-start <= 34 && isLetter(s[start-1]) {
		start--
	}
	if n := end - start; n < 3 || n > 34 || s[start]|0x20 != 'o' || s[start+1]|0x20 != 'n' || (start > 0 && isWord(s[start-1])) {
		return -1
	}
	return start
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

func skipSpace(s string, i int) int {
	for i < len(s) && isSpace(s[i]) {
		i++
	}
	return i
}

// isLetter reports an ASCII letter of either case: only bit 5 tells them apart.
func isLetter(c byte) bool { return c|0x20 >= 'a' && c|0x20 <= 'z' }
func isDigit(c byte) bool  { return c >= '0' && c <= '9' }
func isWord(c byte) bool   { return isLetter(c) || isDigit(c) || c == '_' }

// nameBoundary reports whether a tag name may end before s[i]: a letter, digit or
// hyphen would continue it.
func nameBoundary(s string, i int) bool {
	if i >= len(s) {
		return true
	}
	c := s[i]
	return !isLetter(c) && !isDigit(c) && c != '-'
}

// hasPrefixFold reports whether s starts with lower, comparing ASCII letters
// without regard to case.
func hasPrefixFold(s, lower string) bool {
	if len(s) < len(lower) {
		return false
	}
	for i := range len(lower) {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		if c != lower[i] {
			return false
		}
	}
	return true
}
