import { forward } from "@/lib/rpc/forward";

/**
 * The "I might judge" form on the Hacklytics site, at the URL it has always
 * posted to. Public on purpose: the visitor has no account, so Go holds the
 * protection (the origin allow-list, the CORS answer, the honeypot, the body cap and
 * the limits) and this only forwards. The origin goes with the request because that
 * is what Go's allow-list reads; Go's CORS headers come back with its answer.
 */
export const runtime = "nodejs";
export const dynamic = "force-dynamic";

const toGo = (req: Request) =>
  forward(req, "/forms/judge-interest", {
    headers: ["content-type", "origin"],
    // Go refuses anything over 8 KiB; refuse it here before buffering it.
    maxBodyBytes: 8 * 1024,
  });

export const POST = toGo;
export const OPTIONS = toGo;
