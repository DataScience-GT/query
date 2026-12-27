import { handlers, runCodeRequest } from "@query/auth";
import { AuthRateKind } from "@query/contract/gen/query/v1/authjs_pb";
import { authService } from "@query/auth/backend";
import { siteOrigin } from "@query/core/server";
import { resolveClientIp } from "@/lib/rpc/client-ip";
import { CODES_BUSY, CODES_PAUSED, EMAIL_LIMITED } from "@/lib/email-sign-in";
import { JUDGE_GUEST_COOKIE } from "@query/contract/headers";
import type { NextRequest } from "next/server";

export const { GET } = handlers;

// What the sign-in page reads when no code could be sent right now. next-auth's
// client takes the `error` off the url it is handed, and a bare 429 would read
// as a failure to parse the answer.
const codesBusy = () =>
  Response.json(
    { url: `${siteOrigin()}/login?error=${CODES_BUSY}` },
    { status: 429 },
  );

// What the page reads when the mail account itself is out of quota. Not
// CodesBusy: that is our own cap, with other ways in to offer, and this one
// gets the "come back in an hour" popup.
const emailLimited = () =>
  Response.json(
    { url: `${siteOrigin()}/login?error=${EMAIL_LIMITED}` },
    { status: 429 },
  );

// What the page reads when the email held a sign-in link, not a code, because
// the address is locked out of codes. Auth.js's own answer would send the page
// to wait for a code that is not coming. Whatever Auth.js set on the response
// stays.
const linkSent = (from: Response) => {
  const headers = new Headers(from.headers);
  headers.delete("content-length");
  headers.delete("content-type");
  return Response.json(
    { url: `${siteOrigin()}/login?notice=${CODES_PAUSED}` },
    { status: from.status, headers },
  );
};

// A guest judge's desk belongs to the session it was opened in, so its cookie
// ends with a sign-out: one that Auth.js answers by expiring the session cookie.
// The header is appended by hand, because a cookie set through next/headers
// makes Next rewrite Auth.js's own and drop their Max-Age=0.
const withoutGuestCookie = (from: Response) => {
  const signedOut = from.headers
    .getSetCookie()
    .some((cookie) => /session-token[^=]*=;.*Max-Age=0/i.test(cookie));
  if (!signedOut) return from;
  const headers = new Headers(from.headers);
  const secure = process.env.NODE_ENV === "production" ? "; Secure" : "";
  headers.append(
    "set-cookie",
    `${JUDGE_GUEST_COOKIE}=; Path=/; Max-Age=0; HttpOnly; SameSite=Lax${secure}`,
  );
  return new Response(from.body, { status: from.status, headers });
};

// Each email sign-in sends a message, so one address could otherwise ask for
// mail to any number of inboxes. The caps that hold live in the database
// (sendVerificationRequest): per address, per network, per email domain and for
// the whole deployment. This per-IP bucket stops a single host before it
// reaches them (Go, AuthService.CheckRate).
export async function POST(request: NextRequest) {
  const { pathname } = new URL(request.url);
  if (pathname.endsWith("/signout")) {
    return withoutGuestCookie(await handlers.POST(request));
  }
  if (!pathname.endsWith("/signin/nodemailer")) {
    return handlers.POST(request);
  }

  const ip = resolveClientIp(request.headers.get("x-forwarded-for"));
  const { allowed } = await authService().checkRate({
    kind: AuthRateKind.SIGNIN_EMAIL,
    clientIp: ip,
  });
  if (!allowed) return codesBusy();

  // Auth.js answers "sent" whatever the hook did, so ask the hook.
  const { response, busy, linkOnly, limited } = await runCodeRequest(ip, () =>
    handlers.POST(request),
  );
  if (busy) return codesBusy();
  if (limited) return emailLimited();
  return linkOnly ? linkSent(response) : response;
}

// Return 200 for HEAD requests (email client link preview/prefetch)
// to prevent UnknownAction errors from cluttering logs
export function HEAD() {
  return new Response(null, { status: 200 });
}
