/**
 * Where to send somebody after they sign in, when they arrived from a page that
 * asked them to.
 *
 * Only a same-origin path is ever honoured. A bare `startsWith("/")` is not
 * enough: `//evil.example` and `/\evil.example` are both protocol-relative, so
 * a browser treats them as another origin and an attacker gets a redirect off
 * this site carrying whatever the user does next.
 *
 * Shared by Auth.js, the login screen and the email-code screen because the
 * value has to survive every hop, and a second copy of this check is a second
 * place for the guard to be wrong.
 */
export function safeCallback(raw: string | null | undefined): string | null {
  if (!raw) return null;

  /**
   * URL parsing removes every ASCII tab and newline from the input before the
   * browser works out what origin the value points at (WHATWG URL, "remove all
   * ASCII tab or newline"). So `/\t/evil.example` is read as `//evil.example` —
   * protocol-relative, another origin — while the prefix checks below see a
   * path that starts with a single slash and let it through.
   *
   * `?callbackUrl=/%09/evil.example` is all it takes to reach that, and the
   * verify screen assigns the result straight to `window.location.href`, so the
   * redirect lands on somebody who has just proved who they are.
   *
   * Other C0 controls and DEL have no place in a destination either. A
   * legitimate path never contains one of these, so they are refused rather
   * than stripped — nothing downstream then has to wonder whether it is
   * holding the string that was checked.
   */
  for (let i = 0; i < raw.length; i++) {
    const code = raw.charCodeAt(i);
    if (code < 32 || code === 127) return null;
  }

  if (!raw.startsWith("/")) return null;
  if (raw.startsWith("//") || raw.startsWith("/\\")) return null;
  // Parsing collapses dot segments, so `/.//evil.example` has the path
  // `//evil.example`: another origin to anything that uses the path alone.
  if (new URL(raw, "http://x").pathname.startsWith("//")) return null;
  return raw;
}

/**
 * Auth.js `callbacks.redirect`. A path is joined to this site only after
 * `safeCallback` accepts it. An absolute URL is kept only when it is already
 * this origin and its path would pass the same check. Anything else, including
 * a value `URL` cannot parse, lands on the site origin.
 */
export function safeAuthRedirect(url: string, baseUrl: string): string {
  let origin: string;
  try {
    origin = new URL(baseUrl).origin;
  } catch {
    return baseUrl;
  }

  if (url.startsWith("/")) {
    const path = safeCallback(url);
    return path ? `${origin}${path}` : origin;
  }

  try {
    const next = new URL(url);
    if (next.origin !== origin) return origin;
    if (next.username || next.password) return origin;
    if (next.protocol !== "http:" && next.protocol !== "https:") return origin;
    const path = safeCallback(`${next.pathname}${next.search}${next.hash}`);
    return path ? next.href : origin;
  } catch {
    return origin;
  }
}
