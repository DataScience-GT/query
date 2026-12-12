import type { NextRequest } from "next/server";
import { forward } from "@/lib/rpc/forward";

/**
 * Where Content-Security-Policy violations land while the policy is
 * report-only. Go checks the size, applies the per-address limit and logs the
 * report; it answers 204 either way, so a failed report never looks like a page
 * error to the browser that sent it. Deliberately unauthenticated: the browser
 * sends these without credentials.
 */

/** Reports are small. Anything larger is not a browser. */
const MAX_REPORT_BYTES = 8 * 1024;

export const POST = (request: NextRequest) =>
  forward(request, "/csp-report", {
    headers: ["content-type"],
    maxBodyBytes: MAX_REPORT_BYTES,
  });
