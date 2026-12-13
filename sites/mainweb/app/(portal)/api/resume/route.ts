import { NextResponse } from "next/server";
import type { NextRequest } from "next/server";
import { forward } from "@/lib/rpc/forward";
import { isSameOriginRequest } from "@/lib/same-origin";
import { MAX_RESUME_BYTES } from "@/lib/resume-file";

/**
 * Upload and remove your own resume. Go checks the session, the PDF and the
 * limits and writes the bytes to storage.
 *
 * Not a tRPC procedure: superjson base64s the body and uploadProcedure caps at
 * 2MB, and raising that cap would loosen the avatar path with it.
 */
export const runtime = "nodejs";
export const dynamic = "force-dynamic";

const toGo = (request: NextRequest) =>
  forward(request, "/files/resume", {
    headers: ["content-type", "x-resume-filename"],
    maxBodyBytes: MAX_RESUME_BYTES,
    requireSessionAbove: 0,
  });

export async function POST(request: NextRequest) {
  // The body is raw bytes, so a cross-origin text/plain form can carry a valid
  // PDF and the Lax cookie would still go with it from a sibling host.
  if (!isSameOriginRequest(request.headers)) {
    return NextResponse.json({ error: "Forbidden" }, { status: 403 });
  }
  if (Number(request.headers.get("content-length")) > MAX_RESUME_BYTES) {
    return NextResponse.json(
      { error: "Resume must be 2MB or smaller." },
      { status: 413 },
    );
  }
  return toGo(request);
}

export const DELETE = toGo;
