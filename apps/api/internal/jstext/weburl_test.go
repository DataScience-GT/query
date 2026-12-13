// ports: packages/api/src/lib/web-url.test.ts (isWebUrl; webUrl is a zod schema builder, which has no Go counterpart)
package jstext

import "testing"

func TestIsWebURLAccepts(t *testing.T) {
	t.Parallel()
	for _, s := range []string{"http://a.test", "https://a.test/x?y=1", "HTTPS://A.TEST"} {
		if !IsWebURL(s) {
			t.Errorf("IsWebURL(%q) = false", s)
		}
	}
}

func TestIsWebURLRefuses(t *testing.T) {
	t.Parallel()
	for _, s := range []string{
		"javascript:alert(1)", "data:text/html,<script>1</script>", "mailto:a@b.test", "file:///etc/passwd",
		"ftp://a.test", "not a url", "",
	} {
		if IsWebURL(s) {
			t.Errorf("IsWebURL(%q) = true", s)
		}
	}
}
