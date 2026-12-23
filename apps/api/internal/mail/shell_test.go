// ports: packages/auth/src/email-shell.test.ts
package mail

import (
	"regexp"
	"strings"
	"testing"
)

func page(ctaLabel, ctaURL string) string {
	return renderShell("Registration is open", `<p style="margin: 0 0 16px 0;">Applications close soon.</p>`, ctaLabel, ctaURL, false, 2026)
}

func TestRenderShell(t *testing.T) {
	t.Run("is a plain card: no gradient, no shadow, nothing centred", func(t *testing.T) {
		html := page("Apply now", "https://example.com/apply")
		for _, banned := range []string{"gradient", "box-shadow", "text-align: center"} {
			if strings.Contains(html, banned) {
				t.Errorf("has %q", banned)
			}
		}
		// The ground cell centres the card on the page; no text is centred.
		if n := strings.Count(html, `align="center"`); n != 1 {
			t.Errorf("align=center %d times, want 1", n)
		}
	})

	t.Run("is tables and inline styles, with the ground set on every cell it sits on", func(t *testing.T) {
		html := page("", "")
		if strings.Contains(html, "<style") || regexp.MustCompile(`<div[^>]*display:\s*flex`).MatchString(html) {
			t.Error("has a style block or a flex box")
		}
		if n := strings.Count(html, `role="presentation"`); n < 2 {
			t.Errorf("role=presentation %d times", n)
		}
		// Body, outer table and the cells holding the banner and footer.
		if n := strings.Count(html, "background: #050505"); n < 4 {
			t.Errorf("ground set %d times, want at least 4", n)
		}
	})

	t.Run("is a whole document an email client will not guess about", func(t *testing.T) {
		html := page("", "")
		for _, want := range []string{`<meta charset="utf-8">`, `name="viewport"`, `name="color-scheme" content="dark"`} {
			if !strings.Contains(html, want) {
				t.Errorf("no %s", want)
			}
		}
		if !strings.HasPrefix(html, "<!doctype html>") {
			t.Error("no doctype")
		}
	})

	t.Run("keeps the banner, heading, body and footer", func(t *testing.T) {
		html := page("", "")
		for _, want := range []string{`src="https://datasciencegt.org/email/banner.png"`, `alt="Data Science @ GT"`, "<h1", "Registration is open", "Applications close soon.", "&copy; 2026 Data Science at Georgia Tech"} {
			if !strings.Contains(html, want) {
				t.Errorf("no %q", want)
			}
		}
	})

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
}
