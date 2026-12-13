import { NextResponse } from "next/server";
import type { NextRequest } from "next/server";
import { siteOrigin } from "@query/core/server";
import {
  backToPortal,
  discordService,
  failed,
  isLinkHome,
  returnedState,
  STATE_COOKIE,
} from "@/lib/discord-route";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

/**
 * Discord sends the user back here with ?code=&state=. Go checks the signed
 * state against the signed-in user, then links. On success it goes to the server
 * invite (first join) or the portal; on any failure back to the page the role's
 * card lives on with ?discord=error&reason=. The state must also be the one this
 * browser was given when it was sent to Discord, and is spent by this call.
 */
export async function GET(request: NextRequest) {
  const params = request.nextUrl.searchParams;
  const response = await link(request, params);
  response.cookies.delete({ name: STATE_COOKIE, path: "/api/discord" });
  return response;
}

async function link(request: NextRequest, params: URLSearchParams) {
  let result;
  try {
    result = await discordService(request).completeLink({
      state: returnedState(request),
      code: params.get("code") ?? "",
      denied: !!params.get("error"),
    });
  } catch (error) {
    return failed(error, () =>
      NextResponse.redirect(new URL("/login", siteOrigin())),
    );
  }

  const home = isLinkHome(result.home) ? result.home : undefined;
  if (!result.ok) {
    const extra: Record<string, string> = {};
    if (result.retryAfter) extra.retry = String(result.retryAfter);
    return backToPortal(
      result.hackathon ?? null,
      { discord: "error", reason: result.reason ?? "discord_error", ...extra },
      home,
    );
  }
  if (result.then === "invite" && result.inviteUrl) {
    return NextResponse.redirect(result.inviteUrl);
  }
  return backToPortal(result.hackathon ?? null, { discord: "linked" }, home);
}
