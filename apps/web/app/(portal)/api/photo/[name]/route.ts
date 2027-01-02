import type { NextRequest } from "next/server";
import { forward } from "@/lib/rpc/forward";

/** An uploaded profile photo, which Go reads from storage. user.image links here. */
export const runtime = "nodejs";
export const dynamic = "force-dynamic";

export async function GET(
  request: NextRequest,
  { params }: { params: Promise<{ name: string }> },
) {
  const { name } = await params;
  return forward(request, `/files/photo/${encodeURIComponent(name)}`);
}
