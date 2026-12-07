import { forward, isForeignOrigin, refuse } from "@/lib/rpc/forward";

import { RPC_PREFIX } from "@query/contract/backend";

// A Connect call names `<package>.<Service>/<Method>`. Anything else, `..` and
// `internal` included, is not one, so the path Go gets is always under /rpc.
const SERVICE = /^query\.v1\.[A-Za-z0-9]+$/;
const METHOD = /^[A-Za-z0-9]+$/;

/**
 * The browser's way to Go: `POST /api/rpc/query.v1.<Service>/<Method>`, Connect
 * over JSON. Go checks the session and the method's access for itself; this route
 * checks where the call comes from and what it names. POST only: a read is a POST
 * too, so every call passes the same Origin check the tRPC mutations did.
 */
export async function POST(
  req: Request,
  { params }: { params: Promise<{ path: string[] }> },
) {
  if (isForeignOrigin(req)) {
    return refuse(
      403,
      "permission_denied",
      "Cross-origin mutation requests are not allowed",
    );
  }
  const { path } = await params;
  const [service = "", method = "", ...rest] = path;
  if (!SERVICE.test(service) || !METHOD.test(method) || rest.length > 0) {
    return refuse(404, "not_found", "Not found.");
  }
  return forward(req, `${RPC_PREFIX}/${service}/${method}`, {
    headers: ["content-type", "connect-protocol-version", "connect-timeout-ms"],
  });
}
