import { NextResponse } from "next/server";
import type { NextRequest } from "next/server";
import { siteOrigin } from "@query/core/server";
import { isUuid } from "@/lib/is-uuid";
import { safeCallback } from "@/lib/safe-callback";
import {
  backToPortal,
  discordService,
  failed,
  stateCookie,
} from "@/lib/discord-route";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

/**
 * Starts the Discord link. Also the "Linked Roles Verification URL" in the
 * Discord developer portal, which sends no query: the edition then defaults to
 * the newest live one in which the signed-in user holds a role (an accepted
 * hacker, an approved judge, or a volunteer).
 *
 *   ?hackathon=ID     optional
 *   ?ramadan=1|0      optional; absent keeps the stored choice
 *   ?then=invite      after linking, go to the server invite (default: portal)
 *
 * A GET on purpose: it is a top-level navigation to discord.com, which the
 * CSP's form-action rule does not touch. It changes nothing here; the signed
 * state is what protects the callback. Go checks the session, the limit and who
 * may link, and signs the state; this sets it in a cookie and redirects.
 */
export async function GET(request: NextRequest) {
  const params = request.nextUrl.searchParams;
  const rawHackathon = params.get("hackathon");
  const ramadan = params.get("ramadan");

  let link;
  try {
    link = await discordService(request).startLink({
      hackathonId:
        rawHackathon && isUuid(rawHackathon) ? rawHackathon : undefined,
      ramadan: ramadan === "1" ? true : ramadan === "0" ? false : undefined,
      then: params.get("then") === "invite" ? "invite" : "portal",
    });
  } catch (error) {
    return failed(error, () => {
      const here = safeCallback(
        request.nextUrl.pathname + request.nextUrl.search,
      );
      const login = new URL("/login", siteOrigin());
      if (here) login.searchParams.set("callbackUrl", here);
      return NextResponse.redirect(login);
    });
  }

  if (!link.url || !link.state) {
    return backToPortal(null, {
      discord: "error",
      reason: link.reason ?? "discord_error",
    });
  }
  const response = NextResponse.redirect(link.url);
  response.cookies.set(stateCookie(link.state));
  return response;
}
