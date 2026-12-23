import { describe, expect, it } from "vitest";
import { renderShell } from "../email-shell";

const page = (extra: Partial<Parameters<typeof renderShell>[0]> = {}) =>
  renderShell({
    heading: "Registration is open",
    bodyHtml: '<p style="margin: 0 0 16px 0;">Applications close soon.</p>',
    ...extra,
  });

describe("renderShell", () => {
  it("is a plain card: no gradient, no shadow, nothing centred", () => {
    const html = page({ ctaLabel: "Apply now", ctaUrl: "https://example.com/apply" });

    expect(html).not.toContain("gradient");
    expect(html).not.toContain("box-shadow");
    // The ground cell centres the card on the page; no text is centred.
    expect(html).not.toContain("text-align: center");
    expect(html.match(/align="center"/g)).toHaveLength(1);
  });

  it("is tables and inline styles, with the ground set on every cell it sits on", () => {
    const html = page();

    expect(html).not.toContain("<style");
    expect(html).not.toMatch(/<div[^>]*display:\s*flex/);
    expect(html.match(/role="presentation"/g)?.length).toBeGreaterThanOrEqual(2);
    // Body, outer table and the cells holding the banner and footer.
    expect(html.match(/background: #050505/g)?.length).toBeGreaterThanOrEqual(4);
  });

  it("is a whole document an email client will not guess about", () => {
    const html = page();

    expect(html.startsWith("<!doctype html>")).toBe(true);
    expect(html).toContain('<meta charset="utf-8">');
    expect(html).toContain('name="viewport"');
    expect(html).toContain('name="color-scheme" content="dark"');
  });

  it("keeps the banner, heading, body and footer", () => {
    const html = page();

    expect(html).toContain('src="https://datasciencegt.org/email/banner.png"');
    // What a client that blocks images shows instead.
    expect(html).toContain('alt="Data Science @ GT"');
    expect(html).toContain("<h1");
    expect(html).toContain("Registration is open");
    expect(html).toContain("Applications close soon.");
    expect(html).toContain(String(new Date().getFullYear()));
  });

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

  it("puts the note under the button, and omits it when there is none", () => {
    const withNote = page({
      ctaLabel: "Apply now",
      ctaUrl: "https://example.com/apply",
      note: "You can ignore this.",
    });
    expect(withNote.indexOf("Apply now")).toBeLessThan(
      withNote.indexOf("You can ignore this."),
    );
    expect(page()).not.toContain("margin: 24px 0 0 0");
  });
});
