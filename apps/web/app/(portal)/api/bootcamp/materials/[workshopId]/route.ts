import type { NextRequest } from "next/server";
import { forward } from "@/lib/rpc/forward";
import { expirePublicAnswers } from "@/lib/rpc/public";

export const runtime = "nodejs";
export const dynamic = "force-dynamic";

/** Workshop deletion: Go owns the database row and both stored objects. */
export async function DELETE(
  request: NextRequest,
  { params }: { params: Promise<{ workshopId: string }> },
) {
  const { workshopId } = await params;
  const res = await forward(
    request,
    `/files/bootcamp/${encodeURIComponent(workshopId)}`,
  );
  // Deleting a workshop takes its session off /bootcamp.
  if (res.ok) expirePublicAnswers();
  return res;
}
