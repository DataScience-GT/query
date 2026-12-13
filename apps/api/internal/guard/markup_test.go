// ports: packages/api/src/.internal-tests/security.test.ts (1. Input sanitization, executable markup)
// ports: packages/api/src/.internal-tests/resilience.test.ts (1. Zalgo Character Abuse and Regex Performance Limits, 2. double file extensions)
package guard

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"
)

func TestDangerousRefusesExecutableMarkup(t *testing.T) {
	for name, s := range map[string]string{
		"a script tag":              `<script>alert("xss")</script>hello`,
		"an event handler on a tag": `<img src="invalid.jpg" onerror="alert(1)">`,
		"an svg onload":             `<svg onload="alert(1)">`,
		// A slash is an attribute separator in HTML.
		"a slash before the handler":                "<div/onmouseover=alert(1)>",
		"a slash before the handler2":               "<body/onload=alert(1)>",
		"a javascript: URI as text":                 `javascript:alert("hacked")`,
		"nested tag evasion":                        `<<SCRIPT>alert("xss");//</SCRIPT>`,
		"a closing tag with spaces":                 "< / script >",
		"a handler on a tag the list does not name": "<div onclick = x>",
		"a handler after a long attribute run":      "<a " + strings.Repeat("z", 3000) + " onclick=x>",
	} {
		if !dangerous(s) {
			t.Errorf("%s: %q was let through", name, s)
		}
	}
}

// A hackathon is full of people writing comparisons and generics, and none of it
// may be bounced. SQL is not guessed at either.
func TestDangerousPassesOrdinaryProse(t *testing.T) {
	for _, s := range []string{
		"picks the class where loss<threshold, then retrains vector<int> a<b",
		"onboarding = great",
		"select a track from the list, then update your project",
		"Note: see https://example.com for details",
		"a < b and c > d",
		"<scripty>", "<script-x>", "<imgs>",
		"H͕̽̐e͕̽̐l͕̽̐l͕̽̐o͕̽̐",
		"document.pdf.png",
		"<a>onclick=x",
		"<a xonclick=x>",
	} {
		if dangerous(s) {
			t.Errorf("%q was refused", s)
		}
	}
}

// Case is folded the way an HTML parser folds it.
func TestDangerousFoldsAsciiCase(t *testing.T) {
	for _, s := range []string{"<SCRIPT>", "<ScRiPt src=x>", "JAVASCRIPT:alert(1)", "<A ONCLICK=x>", "<img ONERROR =x>"} {
		if !dangerous(s) {
			t.Errorf("%q was let through", s)
		}
	}
}

// Long input is passed through, not truncated: a length limit belongs in each
// method's own rules, where the error can name the field.
func TestDangerousIsNotLimitedByLength(t *testing.T) {
	if dangerous(strings.Repeat("b", 15000)) || dangerous("A"+strings.Repeat("́", 5000)) {
		t.Error("long plain text was refused")
	}
	if !dangerous(strings.Repeat("b", 15000) + "<script>") {
		t.Error("markup after long text was let through")
	}
}

// The scan answers as the TypeScript scan did on strings it generated, which
// include its edges: a tag with no `>`, a name of 32 and 33 letters, a handler
// after white space, and the same input with and without a closing `>`.
// markup.json was generated from hasDangerousMarkup in packages/api/src/trpc.ts at
// commit 10fe2186, by testdata/gen-markup.mjs, which lives in that commit only.
// "java\nscript:" and the last three cases were set by hand: a tab or newline
// inside the scheme is the one thing the TypeScript scan missed.
func TestDangerousMatchesTypeScript(t *testing.T) {
	raw, err := os.ReadFile("testdata/markup.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		S         string
		Dangerous bool
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	if len(cases) < 1000 {
		t.Fatalf("only %d cases", len(cases))
	}
	for _, c := range cases {
		if got := dangerous(c.S); got != c.Dangerous {
			t.Errorf("%q: got %v, TypeScript says %v", c.S, got, c.Dangerous)
		}
	}
}

// A run of tags that open and never close, with a `>` at the very end, cost the
// TypeScript scan time quadratic in the input. This one is linear.
func TestDangerousIsLinearOnTagRuns(t *testing.T) {
	for name, s := range map[string]string{
		"open tags and a distant >": strings.Repeat("<a", 500_000) + ">",
		"open tags and no >":        strings.Repeat("<a", 500_000),
		"spaces after a <":          "<" + strings.Repeat(" ", 1_000_000) + "x",
		"many ons that fail":        "<a " + strings.Repeat("on ", 300_000) + ">",
		"on and a long name":        "<a " + strings.Repeat("onxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxxx ", 50_000) + ">",
	} {
		start := time.Now()
		dangerous(s)
		if d := time.Since(start); d > 2*time.Second {
			t.Errorf("%s: %v for %d bytes", name, d, len(s))
		}
	}
}
