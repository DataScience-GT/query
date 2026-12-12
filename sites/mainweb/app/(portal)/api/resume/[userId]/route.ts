import type { NextRequest } from "next/server";
import { forward } from "@/lib/rpc/forward";

/** One stored PDF: yours, or anyone's if you are staff. Proxied, not redirected — a signed URL to storage.googleapis.com would leave the origin and CSP frame-src with it. */
export const runtime = "nodejs";
export const dynamic = "force-dynamic";

export async function GET(
  request: NextRequest,
  { params }: { params: Promise<{ userId: string }> },
) {
  const { userId } = await params;
  return forward(request, `/files/resume/${encodeURIComponent(userId)}`);
}
