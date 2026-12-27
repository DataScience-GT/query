import { handlers, runCodeRequest } from "@query/auth";
import { AuthRateKind } from "@query/contract/gen/query/v1/authjs_pb";
import { authService } from "@query/auth/backend";
import { siteOrigin } from "@query/core/server";
import { resolveClientIp } from "@/lib/rpc/client-ip";
import { CODES_BUSY, CODES_PAUSED, EMAIL_LIMITED } from "@/lib/email-sign-in";
import { JUDGE_GUEST_COOKIE } from "@query/contract/headers";
import { cookies } from "next/headers";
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

// Each email sign-in sends a message, so one address could otherwise ask for
// mail to any number of inboxes. The caps that hold live in the database
// (sendVerificationRequest): per address, per network, per email domain and for
// the whole deployment. This per-IP bucket stops a single host before it
// reaches them (Go, AuthService.CheckRate).
export async function POST(request: NextRequest) {
  const { pathname } = new URL(request.url);
  // A guest judge's desk belongs to the session it was opened in.
  if (pathname.endsWith("/signout")) {
    const response = await handlers.POST(request);
    (await cookies()).delete(JUDGE_GUEST_COOKIE);
    return response;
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
