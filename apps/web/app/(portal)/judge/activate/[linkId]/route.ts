import type { NextRequest } from "next/server";
import { cookies } from "next/headers";
import { redirect } from "next/navigation";
import { isUuid } from "@/lib/is-uuid";
import { callerOf } from "@/lib/rpc/forward";
import { CALL_TIMEOUT_MS } from "@/lib/rpc/shared";
import { safeCallback } from "@/lib/safe-callback";
import { Code, ConnectError, createClient } from "@connectrpc/connect";

import {
  backendUrl,
  createBackendTransport,
  RPC_PREFIX,
} from "@query/contract/backend";
import { JudgingDeskService } from "@query/contract/gen/query/v1/judging_desk_pb";
import { JUDGE_GUEST_COOKIE } from "@query/contract/headers";

/**
 * Where a judging room's QR code lands. A signed-in judge is seated in the room
 * and goes to their desk; any other signed-in person gets a guest session for that
 * room and goes to the guest desk to give a name. Nobody judges signed out: with no
 * session this sends them to sign in and back here. Go decides which, as the person who scanned;
 * this sets the cookie and redirects. The redirects are relative so they keep
 * whatever host the proxy in front of us answered on.
 */
export const runtime = "nodejs";
export const dynamic = "force-dynamic";

const DEAD_LINK = "/judge/guest/invalid-link";

export async function GET(
  request: NextRequest,
  { params }: { params: Promise<{ linkId: string }> },
) {
  const { linkId } = await params;
  const sig = request.nextUrl.searchParams.get("sig");
  // The id goes into a uuid column; anything else is a mistyped link, not a 500.
  if (!sig || !isUuid(linkId)) redirect(DEAD_LINK);

  const judging = createClient(
    JudgingDeskService,
    createBackendTransport({
      baseUrl: backendUrl(),
      prefix: RPC_PREFIX,
      timeoutMs: CALL_TIMEOUT_MS,
      caller: () => callerOf(request.headers),
    }),
  );
  let result;
  try {
    result = await judging.activateRoomLink({ linkId, sig });
  } catch (error) {
    // Go is not there, or has no database.
    const { code } = ConnectError.from(error);
    // Judges are accounts: sign in, then come back to this same link.
    if (code === Code.Unauthenticated) {
      const here = safeCallback(
        request.nextUrl.pathname + request.nextUrl.search,
      );
      redirect(
        here ? `/login?callbackUrl=${encodeURIComponent(here)}` : "/login",
      );
    }
    if (code !== Code.Unavailable && code !== Code.FailedPrecondition)
      throw error;
    return new Response(
      "Judging is unavailable right now. Scan the QR code again in a minute.",
      { status: 503, headers: { "content-type": "text/plain; charset=utf-8" } },
    );
  }

  if (result.kind === "invalid" || !result.hackathonId) redirect(DEAD_LINK);
  if (result.kind === "member") redirect(`/judge/${result.hackathonId}`);

  // No token means this browser already holds a live session for this room. The
  // cookie is httpOnly because the desk never reads it, only Go does, and lax so it
  // rides along when a camera app opens the QR code's link.
  if (result.token) {
    (await cookies()).set(JUDGE_GUEST_COOKIE, result.token, {
      httpOnly: true,
      secure: process.env.NODE_ENV === "production",
      sameSite: "lax",
      path: "/",
      maxAge: result.cookieMaxAgeSeconds,
    });
  }
  redirect(`/judge/guest/${result.hackathonId}`);
}
