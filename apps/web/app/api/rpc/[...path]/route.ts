import { forward, isForeignOrigin, refuse } from "@/lib/rpc/forward";
import { expirePublicAnswers } from "@/lib/rpc/public";
import { MethodOptions_IdempotencyLevel } from "@bufbuild/protobuf/wkt";

import { RPC_PREFIX } from "@query/contract/backend";
import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { ClubProjectService } from "@query/contract/gen/query/v1/club_project_pb";

// A Connect call names `<package>.<Service>/<Method>`. Anything else, `..` and
// `internal` included, is not one, so the path Go gets is always under /rpc.
const SERVICE = /^query\.v1\.[A-Za-z0-9]+$/;
const METHOD = /^[A-Za-z0-9]+$/;

// Calls only a Next route makes, as the server. Their answer holds a secret the
// httpOnly cookie keeps from page scripts (the guest token), so the browser's way
// through this proxy does not carry them.
const SERVER_ONLY = new Set(["query.v1.JudgingDeskService/ActivateRoomLink"]);

// Every write that can change what the public pages show. Reads are left out.
const PUBLIC_EDITS = new Set(
  [BootcampService, ClubEventService, ClubProjectService].flatMap((service) =>
    service.methods
      .filter(
        ({ idempotency }) =>
          idempotency !== MethodOptions_IdempotencyLevel.NO_SIDE_EFFECTS,
      )
      .map(({ name }) => `${service.typeName}/${name}`),
  ),
);
// Joining the bootcamp only changes your own membership.
PUBLIC_EDITS.delete(`${BootcampService.typeName}/SetEnrolled`);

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
  if (
    !SERVICE.test(service) ||
    !METHOD.test(method) ||
    rest.length > 0 ||
    SERVER_ONLY.has(`${service}/${method}`)
  ) {
    return refuse(404, "not_found", "Not found.");
  }
  const res = await forward(req, `${RPC_PREFIX}/${service}/${method}`, {
    headers: ["content-type", "connect-protocol-version", "connect-timeout-ms"],
    // Only file uploads are this large, and they need a signed-in caller.
    requireSessionAbove: 1 << 20,
  });
  // A timeout or server error can still follow a saved write. A 4xx can't.
  const refused = res.status >= 400 && res.status < 500;
  if (!refused && PUBLIC_EDITS.has(`${service}/${method}`)) {
    expirePublicAnswers();
  }
  return res;
}
