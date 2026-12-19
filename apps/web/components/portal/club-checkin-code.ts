/**
 * Club event codes: what the door QR encodes and what the scanner accepts.
 *
 * The door QR is a link, `<origin>/checkin?code=<code>`, so a phone's camera app
 * opens it. Codes printed before that held the bare code, so the scanner reads
 * both. Hackathon check-in is a different system: its poster QR
 * is a link to `/hackathons/<id>/checkin`, and the club must not act on it.
 */

const UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i;

export const HACKATHON_CODE_MESSAGE =
  "This is a hackathon code. Use the hackathon's check-in page.";
export const NOT_A_CLUB_CODE_MESSAGE =
  "That QR code is not a club event code. Scan the one on the event screen.";

/** The link the door QR encodes. */
export function clubCheckInUrl(origin: string, code: string): string {
  return `${origin}/checkin?code=${encodeURIComponent(code)}`;
}

export type ScannedCode =
  { kind: "club"; code: string } | { kind: "hackathon" } | { kind: "unknown" };

/** What a scanned value is: a club code, a hackathon link, or neither. */
export function parseScannedCode(raw: string): ScannedCode {
  const value = raw.trim();
  if (UUID.test(value)) return { kind: "club", code: value };

  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return { kind: "unknown" };
  }

  const path = url.pathname.replace(/\/+$/, "");
  if (/^\/hackathons\/[^/]+\/checkin$/.test(path)) return { kind: "hackathon" };
  if (path === "/checkin") {
    const code = url.searchParams.get("code")?.trim() ?? "";
    if (UUID.test(code)) return { kind: "club", code };
  }
  return { kind: "unknown" };
}
