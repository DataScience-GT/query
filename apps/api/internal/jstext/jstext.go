// Package jstext has the string operations a Go port must not approximate,
// because the TypeScript it replaces runs them on JavaScript strings and the
// results are stored or compared.
package jstext

import "strings"

// Trim is s.trim(): it drops ECMAScript white space and line terminators. That
// is not strings.TrimSpace, which keeps U+FEFF and drops U+0085.
func Trim(s string) string {
	return strings.TrimFunc(s, IsSpace)
}

// IsSpace is the predicate behind Trim and Fields: ECMAScript white space.
func IsSpace(r rune) bool {
	switch r {
	case '\t', '\n', '\v', '\f', '\r', ' ', 0xA0, 0x1680, 0x2028, 0x2029, 0x202F, 0x205F, 0x3000, 0xFEFF:
		return true
	}
	return 0x2000 <= r && r <= 0x200A
}

// TrimPtr is Trim(*s), or "" for nil.
func TrimPtr(s *string) string {
	if s == nil {
		return ""
	}
	return Trim(*s)
}
