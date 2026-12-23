package mail

import (
	"slices"
	"strings"
	"text/template"
)

// escapeHTML is escapeHtml in packages/auth/src/email-shell.ts. It is not
// html.EscapeString, which writes &#39; and &#34; where the TypeScript writes
// &#039; and &quot;.
var escapeHTML = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&#039;").Replace

// shellData is what both shells draw from. Every field is final markup: the
// caller has escaped what a person typed.
type shellData struct {
	Heading  string
	BodyHTML string
	CTA      string
	Year     int
}

// The DS@GT shell every message but a Hacklytics one uses: the TypeScript
// renderShell's (packages/auth/src/email-shell.ts, which says why it is built
// this way), the empty line under the button included, where that one has a note.
var plainShell = template.Must(template.New("plain").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>{{.Heading}}</title>
</head>
<body style="margin: 0; padding: 0;">
<table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0">
  <tr>
    <td align="center" style="padding: 24px 12px;">
      <table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0" style="max-width: 560px;">
        <tr>
          <td style="background-color: #050505; background-image: url('https://datasciencegt.org/email/club-header.jpg'); background-position: right center; background-size: cover; background-repeat: no-repeat; border-bottom: 3px solid #00a8a8; border-radius: 12px 12px 0 0; padding: 40px 32px; font-family: -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif; font-size: 26px; line-height: 30px; font-weight: 800; color: #ffffff;">DATA SCIENCE<br>@ GT</td>
        </tr>
        <tr>
          <td style="background: #ffffff; border: 1px solid #dfe5e4; border-top: 0; border-radius: 0 0 12px 12px; padding: 32px;">
            <h1 style="margin: 0 0 12px 0; font-family: -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif; font-size: 26px; line-height: 32px; font-weight: 700; color: #111827;">{{.Heading}}</h1>
            <div style="font-family: -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif; font-size: 16px; line-height: 26px; color: #374151;">{{.BodyHTML}}</div>
            {{.CTA}}
            {{/* where the note went */}}
          </td>
        </tr>
        <tr>
          <td style="padding: 16px 0 0 0; font-family: -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif; font-size: 12px; line-height: 18px; color: #6b7280;">&copy; {{.Year}} Data Science at Georgia Tech</td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>`))

// The Hacklytics shell, for mail about a Hacklytics edition: the same card under
// the event's key art, with its pink. Mail sent before December 2026 shows
// hacklytics.io/email/hacklytics-wordmark.png, and some from that month shows
// banner.png and hacklytics.png in apps/web/public/email, so those files stay.
var hacklyticsShell = template.Must(template.New("hacklytics").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>{{.Heading}}</title>
</head>
<body style="margin: 0; padding: 0;">
<table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0">
  <tr>
    <td align="center" style="padding: 24px 12px;">
      <table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0" style="max-width: 560px;">
        <tr>
          <td style="background-color: #0e0f13; background-image: url('https://datasciencegt.org/email/digital-bloom-header.jpg'); background-position: right center; background-size: cover; background-repeat: no-repeat; border-bottom: 3px solid #ffbfcf; border-radius: 12px 12px 0 0; padding: 40px 32px; font-family: -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif; font-size: 26px; line-height: 30px; font-weight: 800; color: #ffffff;">HACKLYTICS<br><span style="font-size: 16px; font-weight: 700; color: #ffbfcf;">DIGITAL BLOOM</span></td>
        </tr>
        <tr>
          <td style="background: #ffffff; border: 1px solid #dfe5e4; border-top: 0; border-radius: 0 0 12px 12px; padding: 32px;">
            <h1 style="margin: 0 0 12px 0; font-family: -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif; font-size: 26px; line-height: 32px; font-weight: 700; color: #111827;">{{.Heading}}</h1>
            <div style="font-family: -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif; font-size: 16px; line-height: 26px; color: #374151;">{{.BodyHTML}}</div>
            {{.CTA}}
          </td>
        </tr>
        <tr>
          <td style="padding: 16px 0 0 0; font-family: -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif; font-size: 12px; line-height: 18px; color: #6b7280;">Hacklytics is run by Data Science at Georgia Tech (DS@GT). <a href="https://hacklytics.io" style="color: #6b7280; text-decoration: underline;">hacklytics.io</a></td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>`))

// button is the call to action, drawn only when it has both a label and a link.
func button(label, url string, hacklytics bool) string {
	if label == "" || url == "" {
		return ""
	}
	bg, radius, pad, ink, face := "#00a8a8", "6px", "12px 24px", "#031313", "-apple-system, 'Segoe UI', Helvetica, Arial, sans-serif"
	if hacklytics {
		bg, radius, pad, ink, face = "#ffbfcf", "8px", "14px 24px", "#1a0a10", "-apple-system, 'Segoe UI', Helvetica, Arial, sans-serif"
	}
	return `<table role="presentation" border="0" cellspacing="0" cellpadding="0" style="margin: 8px 0 0 0;">
          <tr>
            <td style="background: ` + bg + `; border-radius: ` + radius + `;">
              <a href="` + escapeHTML(url) + `" style="display: inline-block; padding: ` + pad + `; font-family: ` + face + `; font-size: 15px; font-weight: 600; line-height: 20px; color: ` + ink + `; text-decoration: none; border-radius: ` + radius + `;">` + escapeHTML(label) + `</a>
            </td>
          </tr>
        </table>`
}

// renderShell is the whole HTML document for one message.
func renderShell(heading, bodyHTML, ctaLabel, ctaURL string, hacklytics bool, year int) string {
	shell := plainShell
	if hacklytics {
		shell = hacklyticsShell
	}
	var b strings.Builder
	// A template that only prints strings it was given cannot fail on the
	// writer a Builder is.
	_ = shell.Execute(&b, shellData{
		Heading:  escapeHTML(heading),
		BodyHTML: bodyHTML,
		CTA:      button(ctaLabel, ctaURL, hacklytics),
		Year:     year,
	})
	return b.String()
}

// render is the text and the HTML of a message, the year for the footer of the
// DS@GT shell given. An empty paragraph is drawn, as TypeScript draws it, but
// not written into the text.
func render(e Email, year int) (text, html string) {
	var body strings.Builder
	parts := slices.Clone(e.Paragraphs)
	for _, p := range e.Paragraphs {
		body.WriteString(`<p style="margin: 0 0 16px 0;">` + strings.ReplaceAll(escapeHTML(p), "\n", "<br />") + `</p>`)
	}
	if e.CTAURL != "" {
		parts = append(parts, or(e.CTALabel, "Open")+": "+e.CTAURL)
	}
	parts = slices.DeleteFunc(parts, func(p string) bool { return p == "" })
	return strings.Join(parts, "\n\n"), renderShell(e.Heading, body.String(), e.CTALabel, e.CTAURL, e.Hacklytics, year)
}
