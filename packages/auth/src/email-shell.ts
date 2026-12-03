import { ORG_NAME_SPOKEN } from "@query/core";

export const escapeHtml = (value: string) =>
  value
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#039;");

// The shared shell every DS@GT message uses, so an announcement looks like it
// came from the same organisation as the acceptance and the sign-in code.
// Calm and plain: a white card on a light ground, everything left-aligned, one
// accent for the button. Email clients ignore most CSS, so it is tables with
// inline styles only, and the ground is set on every cell that sits on it so a
// client that drops the body background still shows it. `bodyHtml` is trusted
// markup: whoever builds it escapes what a person typed. `note` is plain text
// under the button, for the line nobody has to act on.
export const renderShell = ({
  heading,
  bodyHtml,
  ctaLabel,
  ctaUrl,
  note,
}: {
  heading: string;
  bodyHtml: string;
  ctaLabel?: string;
  ctaUrl?: string;
  note?: string;
}) => {
  const ground = "#f4f5f7";
  const card = "#ffffff";
  const rule = "#e5e7eb";
  const ink = "#111827";
  const ink2 = "#374151";
  const ink3 = "#6b7280";
  const accent = "#10b981";
  const onAccent = "#052e21";
  const mark = "#047857";
  const sans =
    "-apple-system, 'Segoe UI', Helvetica, Arial, sans-serif";

  const cta =
    ctaLabel && ctaUrl
      ? `<table role="presentation" border="0" cellspacing="0" cellpadding="0" style="margin: 8px 0 0 0;">
          <tr>
            <td style="background: ${accent}; border-radius: 6px;">
              <a href="${escapeHtml(ctaUrl)}" style="display: inline-block; padding: 12px 24px; font-family: ${sans}; font-size: 15px; font-weight: 600; line-height: 20px; color: ${onAccent}; text-decoration: none; border-radius: 6px;">${escapeHtml(ctaLabel)}</a>
            </td>
          </tr>
        </table>`
      : "";

  const footnote = note
    ? `<p style="margin: 24px 0 0 0; font-family: ${sans}; font-size: 13px; line-height: 20px; color: ${ink3};">${escapeHtml(note)}</p>`
    : "";

  return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta name="color-scheme" content="light">
<meta name="supported-color-schemes" content="light">
<title>${escapeHtml(heading)}</title>
</head>
<body style="margin: 0; padding: 0; background: ${ground};">
<table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0" style="background: ${ground};">
  <tr>
    <td align="center" style="padding: 32px 16px; background: ${ground};">
      <table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0" style="max-width: 560px;">
        <tr>
          <td style="padding: 0 0 20px 0; background: ${ground}; font-family: ${sans}; font-size: 17px; line-height: 24px; font-weight: 300; color: ${ink};">DataScience<span style="font-weight: 600; color: ${mark};">GT</span></td>
        </tr>
        <tr>
          <td style="background: ${card}; border: 1px solid ${rule}; border-radius: 8px; padding: 32px;">
            <h1 style="margin: 0 0 16px 0; font-family: ${sans}; font-size: 22px; line-height: 30px; font-weight: 600; color: ${ink};">${escapeHtml(heading)}</h1>
            <div style="font-family: ${sans}; font-size: 16px; line-height: 26px; color: ${ink2};">${bodyHtml}</div>
            ${cta}
            ${footnote}
          </td>
        </tr>
        <tr>
          <td style="padding: 20px 4px 0 4px; background: ${ground}; font-family: ${sans}; font-size: 12px; line-height: 18px; color: ${ink3};">&copy; ${new Date().getFullYear()} ${escapeHtml(ORG_NAME_SPOKEN)}</td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>`;
};
