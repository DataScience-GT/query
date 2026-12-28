// Package ptr has the helpers for optional values held as pointers.
package ptr

// Deref is the value p points to, or its zero value for nil.
func Deref[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}

// NilIfEmpty is s, or nil when it is nil or empty: `value || null`.
func NilIfEmpty(s *string) *string {
	if s == nil || *s == "" {
		return nil
	}
	return s
}

// NonNil is s, or an empty slice for nil, which would be written as null.
func NonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}
