import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { NextResponse } from "next/server";
import type { NextRequest } from "next/server";

import {
  backendUrl,
  createBackendTransport,
  RPC_PREFIX,
} from "@query/contract/backend";
import { DiscordService } from "@query/contract/gen/query/v1/discord_pb";
import { siteOrigin } from "@query/core/server";
import { hackathonPathSegment } from "@/lib/hackathon-slug";
import { callerOf } from "@/lib/rpc/forward";
import { CALL_TIMEOUT_MS } from "@/lib/rpc/shared";

/** Where the person goes back to, which is where that role's Discord card lives. */
export type LinkHome = "hackathon" | "judge" | "scan" | "volunteer";

const HOMES: readonly string[] = ["hackathon", "judge", "scan", "volunteer"];

export const isLinkHome = (home: string | undefined): home is LinkHome =>
  home !== undefined && HOMES.includes(home);

/** The cookie that holds the signed state between the connect step and the callback. */
export const STATE_COOKIE = "discord_link_state";

/** Long enough to sign in at Discord, as long as the state itself is good for. */
const STATE_MAX_AGE_SECONDS = 10 * 60;

/** Where the call from this request goes: the Go service, as the person who made it. */
export function discordService(request: Request) {
  return createClient(
    DiscordService,
    createBackendTransport({
      baseUrl: backendUrl(),
      prefix: RPC_PREFIX,
      timeoutMs: CALL_TIMEOUT_MS,
      caller: () => callerOf(request.headers),
    }),
  );
}

/**
 * The state is set as a cookie the callback must give back: the state names the
 * signed-in person, and the cookie names the browser that was sent to Discord.
 * It is not readable by a script, and rides the redirect back from discord.com
 * (a top-level GET), which SameSite=Lax allows.
 */
export const stateCookie = (value: string) => ({
  name: STATE_COOKIE,
  value,
  httpOnly: true,
  sameSite: "lax" as const,
  secure: siteOrigin().startsWith("https:"),
  path: "/api/discord",
  maxAge: STATE_MAX_AGE_SECONDS,
});

/**
 * The state Discord sent back, if it is the one this browser was given; empty
 * when it is missing or is not, which Go reads as a bad state.
 */
export function returnedState(request: NextRequest): string {
  const sent = request.nextUrl.searchParams.get("state");
  const kept = request.cookies.get(STATE_COOKIE)?.value;
  return sent && kept === sent ? sent : "";
}

/**
 * What a call to Go that did not answer means for a route. The signed-out are
 * sent to sign in, and a Discord that is not set up is not there; anything else
 * is Discord or Go failing, which the person is told as a Discord error.
 */
export function failed(
  error: unknown,
  signedOut: () => NextResponse,
): NextResponse {
  const code = ConnectError.from(error).code;
  if (code === Code.Unauthenticated) return signedOut();
  if (code === Code.NotFound) {
    return NextResponse.json({ error: "Not available" }, { status: 404 });
  }
  return backToPortal(null, { discord: "error", reason: "discord_error" });
}

/**
 * Back to the page the person's Discord card lives on, with a Discord outcome:
 * the hackathon page for a hacker, the judge page for a judge, the check-in
 * desk for a volunteer on the staff tier, the application page for one who
 * was approved without it. The dashboard when no edition is known.
 */
export function backToPortal(
  hackathon: { id: string; name: string } | null,
  params: Record<string, string>,
  home: LinkHome = "hackathon",
) {
  const path = !hackathon
    ? "/dashboard"
    : home === "judge"
      ? "/judge"
      : home === "scan"
        ? "/scan"
        : `/hackathons/${hackathonPathSegment(hackathon.name, hackathon.id)}${home === "volunteer" ? "/volunteer" : ""}`;
  const url = new URL(path, siteOrigin());
  // The card is on the overview tab, which is not the default on event days.
  if (hackathon && home === "hackathon") url.searchParams.set("tab", "INFO");
  for (const [k, v] of Object.entries(params)) url.searchParams.set(k, v);
  return NextResponse.redirect(url);
}
