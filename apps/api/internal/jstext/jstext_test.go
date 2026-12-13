// ports: none, new in the Go backend (the Trim cases were checked against node)
package jstext

import "testing"

func TestTrim(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ in, want string }{
		"ascii":                    {" \t\r\n a b \v\f", "a b"},
		"BOM is space":             {"\uFEFFa\uFEFF", "a"},
		"NEL is not space":         {"\u0085a\u0085", "\u0085a\u0085"},
		"no-break and ideographic": {"\u00A0\u3000a\u2003", "a"},
		"line separators":          {"\u2028a\u2029", "a"},
		"inner space stays":        {"a  b", "a  b"},
		"all space":                {" \n ", ""},
	} {
		if got := Trim(tc.in); got != tc.want {
			t.Errorf("%s: Trim(%q) = %q, want %q", name, tc.in, got, tc.want)
		}
	}
}
