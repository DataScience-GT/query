import type { NextRequest } from "next/server";
import { forward } from "@/lib/rpc/forward";

/**
 * Prometheus scrape target, served by Go at /metrics, which checks the bearer
 * token and answers a request without it with a 404. Node runtime and never
 * cached: the whole point is a fresh read.
 */
export const runtime = "nodejs";
export const dynamic = "force-dynamic";

export const GET = (request: NextRequest) =>
  forward(request, "/metrics", { headers: ["authorization"] });
