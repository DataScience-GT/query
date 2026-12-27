import { describe, expect, it } from "vitest";
import { renderShell } from "../email-shell";

const page = (extra: Partial<Parameters<typeof renderShell>[0]> = {}) =>
  renderShell({
    heading: "Registration is open",
    bodyHtml: '<p style="margin: 0 0 16px 0;">Applications close soon.</p>',
    ...extra,
  });

describe("renderShell", () => {
  it("draws the button only when it has both a label and a link", () => {
    expect(page()).not.toContain("<a ");
    expect(page({ ctaLabel: "Apply now" })).not.toContain("<a ");
    expect(page({ ctaUrl: "https://example.com" })).not.toContain("<a ");

    const html = page({ ctaLabel: "Apply now", ctaUrl: "https://example.com/apply" });
    expect(html).toContain('href="https://example.com/apply"');
    expect(html).toContain(">Apply now</a>");
  });

  it("escapes the heading, the button and the note, but not the body it is handed", () => {
    const html = renderShell({
      heading: "<b>Hi</b>",
      bodyHtml: "<p>ok</p>",
      ctaLabel: '"><script>x</script>',
      ctaUrl: 'https://example.com/?a="b"&c=d',
      note: "Not <you>?",
    });

    expect(html).toContain("&lt;b&gt;Hi&lt;/b&gt;");
    expect(html).not.toContain("<script>");
    expect(html).toContain("&quot;&gt;&lt;script&gt;");
    expect(html).toContain('href="https://example.com/?a=&quot;b&quot;&amp;c=d"');
    expect(html).toContain("Not &lt;you&gt;?");
    expect(html).toContain("<p>ok</p>");
  });
});
