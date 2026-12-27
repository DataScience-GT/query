import { NextResponse } from "next/server";
import { authService } from "@query/auth/backend";
import {
  AuthRateKind,
  AuthVerifyStatus,
} from "@query/contract/gen/query/v1/authjs_pb";
import { siteOrigin } from "@query/core/server";
import { resolveClientIp } from "@/lib/rpc/client-ip";
import { timestampDate } from "@bufbuild/protobuf/wkt";
import type { NextRequest } from "next/server";

/**
 * Code-based email verification endpoint.
 *
 * Accepts POST { code, email }. Go (AuthService.VerifyCode) checks the code,
 * charges wrong guesses, consumes it and creates the session; this route sets
 * the session cookie and returns the redirect URL.
 */

/** First character kept, the rest of the local part starred: a***@domain. */
function maskEmail(email: string) {
  const [local = "", domain = ""] = email.replace(/[\n\r]/g, "").split("@");
  return `${local.slice(0, 1)}***@${domain}`;
}

const TOO_MANY = {
  success: false,
  error: "Too many attempts. Please try again later.",
} as const;

// A lock is not a dead end for the address's owner: asking for a new email while
// codes are paused sends a sign-in link.
const CODES_PAUSED = {
  success: false,
  error:
    "Codes for this address are paused for a while after too many wrong tries. Go back and ask for a new email: it will have a sign-in link instead of a code.",
} as const;

/**
 * Cross-site login CSRF: a page on another origin could otherwise POST an
 * attacker's own code and sign a victim's browser into the attacker's account.
 * Requires a JSON body (not sendable by a plain cross-site form) and a
 * same-origin Origin, or Sec-Fetch-Site: same-origin where Origin is absent.
 */
function isSameOriginJson(request: NextRequest) {
  const type = request.headers.get("content-type") ?? "";
  if (!type.toLowerCase().startsWith("application/json")) return false;
  const origin = request.headers.get("origin");
  if (origin) return origin === siteOrigin();
  return request.headers.get("sec-fetch-site") === "same-origin";
}

// One answer for a wrong code and for none live, which is also what too many
// wrong tries leave behind, so it names both ways on.
const invalidCode = () =>
  NextResponse.json(
    {
      success: false,
      error: "That code didn't work. Check it, or request a new one.",
    },
    { status: 401 },
  );

export async function POST(request: NextRequest) {
  try {
    if (!isSameOriginJson(request)) {
      return NextResponse.json(
        { success: false, error: "Forbidden." },
        { status: 403 },
      );
    }
    const body: unknown = await request.json().catch(() => null);
    // Whatever was sent becomes a string, and Go is the only judge of it: an
    // empty or oversized code or address is answered as a wrong code.
    const field = (name: string) => {
      const value = (body as Record<string, unknown> | null)?.[name];
      return typeof value === "string" ? value : "";
    };
    const code = field("code");
    const email = field("email");
    const safeEmail = maskEmail(email);

    /**
     * Throttle the identity being attacked, not the connection.
     *
     * The code is six digits and grants a 30-day session, so the only thing
     * standing between a guesser and someone else's account is this limit.
     * Keying it on X-Forwarded-For made it decorative: that header is set by
     * the caller, and a fresh value per request mints a fresh bucket every
     * time. The IP is still mixed in to slow a single host down, but the
     * per-email bucket is what actually bounds the guess rate. Both live in Go,
     * and hold across instances when Redis is on.
     */
    const ip = resolveClientIp(request.headers.get("x-forwarded-for"));
    const go = authService();
    const { allowed } = await go.checkRate({
      kind: AuthRateKind.VERIFY_EMAIL,
      clientIp: ip,
      email,
    });
    if (!allowed) {
      return NextResponse.json(TOO_MANY, { status: 429 });
    }

    const result = await go.verifyCode({ email, code });

    switch (result.status) {
      case AuthVerifyStatus.OK:
        break;
      case AuthVerifyStatus.PAUSED:
        return NextResponse.json(CODES_PAUSED, { status: 429 });
      case AuthVerifyStatus.EXPIRED:
        console.warn(`[verify-email] Code expired for ${safeEmail}`);
        return NextResponse.json(
          {
            success: false,
            error: "Code has expired. Please request a new one.",
          },
          { status: 401 },
        );
      case AuthVerifyStatus.NO_LIVE_CODE:
        console.warn(`[verify-email] No live code for ${safeEmail}`);
        return invalidCode();
      default:
        console.warn(`[verify-email] Wrong code for ${safeEmail}`);
        return invalidCode();
    }

    // Build JSON response with Set-Cookie header
    const baseUrl = siteOrigin();
    const isSecure = baseUrl.startsWith("https");
    const cookieName = isSecure
      ? "__Secure-authjs.session-token"
      : "authjs.session-token";

    const response = NextResponse.json({
      success: true,
      redirectUrl: "/dashboard",
    });

    response.cookies.set(cookieName, result.sessionToken, {
      httpOnly: true,
      sameSite: "lax",
      secure: isSecure,
      path: "/",
      expires: result.sessionExpires && timestampDate(result.sessionExpires),
    });

    return response;
  } catch (error: unknown) {
    console.error("[verify-email] Error:", error);
    return NextResponse.json(
      { success: false, error: "Server error. Please try again." },
      { status: 500 },
    );
  }
}
