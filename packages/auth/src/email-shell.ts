import { ORG_NAME_SPOKEN } from "@query/core";

export const escapeHtml = (value: string) =>
  value
    .replace(/&/g, "&amp;")
    .replace(/</g, "&lt;")
    .replace(/>/g, "&gt;")
    .replace(/"/g, "&quot;")
    .replace(/'/g, "&#039;");

// The shell of the sign-in emails, in the site's look: the homepage hero as a
// banner over a near-black card, everything left-aligned, teal for the one
// thing to act on. The banner is an image with the name as its alt text, since
// many clients block images until asked. Email clients ignore most CSS, so it is tables with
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
  const ground = "#050505";
  const card = "#0c1212";
  const rule = "#1c2b2b";
  const ink = "#ffffff";
  const ink2 = "#c3cfce";
  const ink3 = "#8a9695";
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
<meta name="color-scheme" content="dark">
<meta name="supported-color-schemes" content="dark">
<title>${escapeHtml(heading)}</title>
</head>
<body style="margin: 0; padding: 0; background: ${ground};">
<table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0" style="background: ${ground};">
  <tr>
    <td align="center" style="padding: 32px 16px; background: ${ground};">
      <table role="presentation" width="100%" border="0" cellspacing="0" cellpadding="0" style="max-width: 560px;">
        <tr>
          <td style="background: ${ground}; border: 1px solid ${rule}; border-bottom: 3px solid ${accent}; border-radius: 12px 12px 0 0;"><img src="https://datasciencegt.org/email/banner.png" width="558" alt="Data Science @ GT" style="display: block; width: 100%; height: auto; border: 0; border-radius: 11px 11px 0 0; font-family: ${sans}; font-size: 24px; line-height: 72px; font-weight: 700; color: ${ink};"></td>
        </tr>
        <tr>
          <td style="background: ${card}; border: 1px solid ${rule}; border-top: 0; border-radius: 0 0 12px 12px; padding: 32px;">
            <h1 style="margin: 0 0 12px 0; font-family: ${sans}; font-size: 28px; line-height: 34px; font-weight: 700; letter-spacing: -0.5px; color: ${ink};">${escapeHtml(heading)}</h1>
            <div style="font-family: ${sans}; font-size: 16px; line-height: 26px; color: ${ink2};">${bodyHtml}</div>
            ${cta}
            ${footnote}
          </td>
        </tr>
        <tr>
          <td style="padding: 20px 0 0 0; background: ${ground}; font-family: ${sans}; font-size: 12px; line-height: 18px; color: ${ink3};">&copy; ${new Date().getFullYear()} ${escapeHtml(ORG_NAME_SPOKEN)}</td>
        </tr>
      </table>
    </td>
  </tr>
</table>
</body>
</html>`;
};
