import { NextResponse } from "next/server";
import type { NextRequest } from "next/server";
import { forward } from "@/lib/rpc/forward";

/**
 * The resume book: every matching resume as one ZIP, streamed by Go.
 *
 * GET, not POST: the browser downloads it by navigating, so a 1.5 GB book
 * streams to disk. Fetching it would put the whole thing in a Blob in the tab
 * first. Nothing here writes, so a read over GET is what it looks like.
 */
export const runtime = "nodejs";
export const dynamic = "force-dynamic";

export async function GET(request: NextRequest) {
  // Another site could otherwise navigate a staff browser here and start the
  // multi-GB stream. A click inside the app sends same-origin, a typed URL or
  // bookmark sends none; non-browser clients send no header at all and still
  // need a session cookie, so absent is allowed.
  const fetchSite = request.headers.get("sec-fetch-site");
  if (fetchSite && fetchSite !== "same-origin" && fetchSite !== "none") {
    return NextResponse.json({ error: "Forbidden" }, { status: 403 });
  }
  return forward(request, "/files/resume-book");
}
