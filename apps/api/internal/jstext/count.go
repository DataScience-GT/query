package jstext

import (
	"fmt"
	"unicode/utf16"
)

// UTF16Len is string.length, which is what zod's length rules count.
func UTF16Len(s string) int {
	n := 0
	for _, r := range s {
		n += utf16.RuneLen(r)
	}
	return n
}

// Plural is "1 one" for n of 1 and "n many" for any other count.
func Plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
