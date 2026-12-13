package jstext

import "strings"

// Fields is s.trim().split(/\s+/) without the empty string that JavaScript
// returns for a blank s: the runs of white space between words are one
// separator, and the ends are dropped. A blank s has no fields.
func Fields(s string) []string {
	return strings.FieldsFunc(s, isSpace)
}
