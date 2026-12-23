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

// The DS@GT shell every message but a Hacklytics one uses: the homepage
// hero as a banner over a near-black card, tables and inline styles only, the ground set on every cell it
// sits on so a client that drops the body background still shows it. The
// whitespace is the TypeScript renderShell's to the byte, the line under the
// button included (it held the note, which only sign-in
// codes use).
var plainShell = template.Must(template.New("plain").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="dark">
<meta name="supported-color-schemes" content="dark">
<title>{{.Heading}}</title>
</head>
<body style="margin: 0; padding: 0; background: #050505;">
<table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0" style="background: #050505;">
  <tr>
    <td align="center" style="padding: 32px 16px; background: #050505;">
      <table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0" style="max-width: 560px;">
        <tr>
          <td style="background: #050505; border: 1px solid #1c2b2b; border-bottom: 3px solid #00a8a8; border-radius: 12px 12px 0 0;"><img src="https://datasciencegt.org/email/banner.png" width="558" alt="Data Science @ GT" style="display: block; width: 100%; height: auto; border: 0; border-radius: 11px 11px 0 0; font-family: -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif; font-size: 24px; line-height: 72px; font-weight: 700; color: #ffffff;"></td>
        </tr>
        <tr>
          <td style="background: #0c1212; border: 1px solid #1c2b2b; border-top: 0; border-radius: 0 0 12px 12px; padding: 32px;">
            <h1 style="margin: 0 0 12px 0; font-family: -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif; font-size: 28px; line-height: 34px; font-weight: 700; letter-spacing: -0.5px; color: #ffffff;">{{.Heading}}</h1>
            <div style="font-family: -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif; font-size: 16px; line-height: 26px; color: #c3cfce;">{{.BodyHTML}}</div>
            {{.CTA}}
            {{/* where the note went */}}
          </td>
        </tr>
        <tr>
          <td style="padding: 20px 0 0 0; background: #050505; font-family: -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif; font-size: 12px; line-height: 18px; color: #8a9695;">&copy; {{.Year}} Data Science at Georgia Tech</td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>`))

// The Hacklytics shell, for mail about a Hacklytics edition: the event site's
// dark ground, bloom pink button and key art. Email clients load almost no web
// fonts, so the wordmark is part of the banner and the text faces fall back to
// system ones. Mail already sent shows hacklytics.io/email/hacklytics-wordmark.png,
// so that file stays.
var hacklyticsShell = template.Must(template.New("hacklytics").Parse(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="dark">
<meta name="supported-color-schemes" content="dark">
<link href="https://fonts.googleapis.com/css2?family=Instrument+Sans:wght@400;600&family=Silkscreen&display=swap" rel="stylesheet">
</head>
<body style="margin: 0; padding: 0; background: #0e0f13;">
<table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0" style="background: #0e0f13;">
  <tr>
    <td align="center" style="padding: 32px 16px; background: #0e0f13;">
      <table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0" style="max-width: 560px;">
        <tr>
          <td style="background: #0e0f13; border: 1px solid #262731; border-bottom: 3px solid #ffbfcf; border-radius: 12px 12px 0 0;"><a href="https://hacklytics.io" style="text-decoration: none;"><img src="https://datasciencegt.org/email/hacklytics.png" width="558" alt="Hacklytics" style="display: block; width: 100%; height: auto; border: 0; border-radius: 11px 11px 0 0; font-family: 'Silkscreen', 'Courier New', Courier, monospace; font-size: 24px; line-height: 72px; color: #f3f5f8;"></a></td>
        </tr>
        <tr>
          <td style="background: #15171d; border: 1px solid #262731; border-top: 0; border-radius: 0 0 12px 12px; padding: 32px;">
            <h1 style="margin: 0 0 20px 0; font-family: 'Silkscreen', 'Courier New', Courier, monospace; font-size: 26px; line-height: 32px; font-weight: 400; color: #f3f5f8;">{{.Heading}}</h1>
            <div style="font-family: 'Instrument Sans', -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif; font-size: 16px; line-height: 26px; color: #b4bac6;">{{.BodyHTML}}</div>
            {{.CTA}}
          </td>
        </tr>
        <tr>
          <td style="padding: 24px 4px 0 4px; background: #0e0f13; font-family: 'Instrument Sans', -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif; font-size: 12px; line-height: 18px; color: #8f96a5;">
            Hacklytics is run by Data Science at Georgia Tech (DS@GT).
            <a href="https://hacklytics.io" style="color: #8f96a5; text-decoration: underline;">hacklytics.io</a>
          </td>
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
		bg, radius, pad, ink, face = "#ffbfcf", "8px", "14px 24px", "#1a0a10", "'Instrument Sans', -apple-system, 'Segoe UI', Helvetica, Arial, sans-serif"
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
