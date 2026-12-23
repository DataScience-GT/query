import { ORG_NAME_SPOKEN } from "@query/core";

export const escapeHtml = (value: string) =>
  value
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#039;");

// The shell of the sign-in emails: a white card under a dark header with the
// homepage's waves and globe. The header's name is text over a background image,
// so a client that blocks images (Gmail does in Spam) shows a plain dark header
// and no broken picture. Nothing is painted outside the card, because a mail app
// puts it on its own page. Email clients ignore most CSS, so it is tables with
// inline styles only. `bodyHtml` is trusted markup: whoever builds it escapes
// what a person typed. `note` is plain text under the button, for the line
// nobody has to act on.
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
  const dark = "#050505";
  const card = "#ffffff";
  const rule = "#dfe5e4";
  const ink = "#111827";
  const ink2 = "#374151";
  const ink3 = "#6b7280";
  const accent = "#00a8a8";
  const onAccent = "#031313";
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
<body style="margin: 0; padding: 0;">
<table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0">
  <tr>
    <td align="center" style="padding: 24px 12px;">
      <table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0" style="max-width: 560px;">
        <tr>
          <td style="background-color: ${dark}; background-image: url('https://datasciencegt.org/email/club-header.jpg'); background-position: right center; background-size: cover; background-repeat: no-repeat; border-bottom: 3px solid ${accent}; border-radius: 12px 12px 0 0; padding: 40px 32px; font-family: ${sans}; font-size: 26px; line-height: 30px; font-weight: 800; color: #ffffff;">DATA SCIENCE<br>@ GT</td>
        </tr>
        <tr>
          <td style="background: ${card}; border: 1px solid ${rule}; border-top: 0; border-radius: 0 0 12px 12px; padding: 32px;">
            <h1 style="margin: 0 0 12px 0; font-family: ${sans}; font-size: 26px; line-height: 32px; font-weight: 700; color: ${ink};">${escapeHtml(heading)}</h1>
            <div style="font-family: ${sans}; font-size: 16px; line-height: 26px; color: ${ink2};">${bodyHtml}</div>
            ${cta}
            ${footnote}
          </td>
        </tr>
        <tr>
          <td style="padding: 16px 0 0 0; font-family: ${sans}; font-size: 12px; line-height: 18px; color: ${ink3};">&copy; ${new Date().getFullYear()} ${escapeHtml(ORG_NAME_SPOKEN)}</td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>`;
};
