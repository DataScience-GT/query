// ports: packages/auth/src/email-shell.test.ts
package mail

import (
	"strings"
	"testing"
)

func page(ctaLabel, ctaURL string) string {
	return renderShell("Registration is open", `<p style="margin: 0 0 16px 0;">Applications close soon.</p>`, ctaLabel, ctaURL, false, 2026)
}

func TestRenderShell(t *testing.T) {
	t.Run("draws the button only when it has both a label and a link", func(t *testing.T) {
		for _, html := range []string{page("", ""), page("Apply now", ""), page("", "https://example.com")} {
			if strings.Contains(html, "<a ") {
				t.Error("a button without both a label and a link")
			}
		}
		html := page("Apply now", "https://example.com/apply")
		if !strings.Contains(html, `href="https://example.com/apply"`) || !strings.Contains(html, ">Apply now</a>") {
			t.Error("no button")
		}
	})

	t.Run("escapes the heading and the button, but not the body it is handed", func(t *testing.T) {
		html := renderShell("<b>Hi</b>", "<p>ok</p>", `"><script>x</script>`, `https://example.com/?a="b"&c=d`, false, 2026)
		for _, want := range []string{
			"&lt;b&gt;Hi&lt;/b&gt;", "&quot;&gt;&lt;script&gt;",
			`href="https://example.com/?a=&quot;b&quot;&amp;c=d"`, "<p>ok</p>",
		} {
			if !strings.Contains(html, want) {
				t.Errorf("no %q", want)
			}
		}
		if strings.Contains(html, "<script>") {
			t.Error("a script tag got through")
		}
	})

	t.Run("escapes the paragraphs of a message", func(t *testing.T) {
		_, html := render(Email{Paragraphs: []string{"<script>x</script>"}}, 2030)
		if !strings.Contains(html, "&lt;script&gt;") || strings.Contains(html, "<script>") {
			t.Error("a paragraph was not escaped")
		}
	})
}
