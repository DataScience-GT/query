import type { NextRequest } from "next/server";
import { NextResponse } from "next/server";
import { forward } from "@/lib/rpc/forward";
import { isSameOriginRequest } from "@/lib/same-origin";

/** ZIP bytes stay outside Connect, so they are streamed rather than base64 encoded. */
export const runtime = "nodejs";
export const dynamic = "force-dynamic";

/**
 * A 20MB policy cap leaves headroom below Cloud Run's 32MiB HTTP/1 request
 * ceiling. Go counts the bytes that arrive, so this only turns a declared
 * oversize away before reading it.
 */
const MAX_BOOTCAMP_ZIP_BYTES = 20 * 1024 * 1024;

type Context = { params: Promise<{ workshopId: string; kind: string }> };

async function toGo(request: NextRequest, { params }: Context) {
  const { workshopId, kind } = await params;
  return forward(
    request,
    `/files/bootcamp/${encodeURIComponent(workshopId)}/${encodeURIComponent(kind)}`,
    {
      headers: ["content-type", "x-bootcamp-filename"],
      maxBodyBytes: MAX_BOOTCAMP_ZIP_BYTES,
      requireSessionAbove: 0,
    },
  );
}

export async function POST(request: NextRequest, context: Context) {
  // Raw-byte upload: see the same check on the resume route.
  if (!isSameOriginRequest(request.headers)) {
    return NextResponse.json({ error: "Forbidden" }, { status: 403 });
  }
  if (Number(request.headers.get("content-length")) > MAX_BOOTCAMP_ZIP_BYTES) {
    return NextResponse.json(
      { error: "Workshop ZIP must be 20MB or smaller." },
      { status: 413 },
    );
  }
  return toGo(request, context);
}

export const DELETE = toGo;
export const GET = toGo;
