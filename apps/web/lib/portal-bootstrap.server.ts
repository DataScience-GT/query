import type { Session } from "next-auth";
import { hasSession, load, prefetch } from "@/lib/rpc/server";

import { auth } from "@query/auth";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { UserService } from "@query/contract/gen/query/v1/user_pb";

/** Only what the browser's own session carries, never the session token. */
function browserSession({ user, expires }: Session) {
  const session: Session = {
    expires: expires ?? "",
    user: {
      id: user?.id,
      name: user?.name,
      email: user?.email,
      image: user?.image,
    } as Session["user"],
  };
  return session;
}

/**
 * Just the session, for pages that mount SessionProvider and nothing else. A
 * failed lookup returns undefined, so the browser asks for it as it would for
 * a visitor with no session.
 */
export async function loadPortalSession() {
  const session = await auth().catch(() => null);
  return session?.user ? browserSession(session) : undefined;
}

/**
 * What every signed-in portal page needs before it can draw: who is signed in
 * and the two reads the sidebar makes. The session seeds SessionProvider; the
 * reads land in the request's QueryClient, which `HydrateClient` hands to the
 * browser, so it makes no Connect round trip for the portal context after
 * hydration. The sidebar is drawn from the same two reads on the server, so
 * they come back as plain values too. `navFailed` says a read for a visitor
 * with a session cookie failed or found no session, so the nav may have been
 * drawn from less than it should have been.
 */
export async function loadPortalBootstrap() {
  if (!(await hasSession())) {
    return {
      session: undefined,
      portal: undefined,
      registrations: undefined,
      navFailed: false,
    };
  }

  // Both reads start now. The registrations read does not depend on the portal
  // context except to be thrown away for staff, and waiting for it first put a
  // round trip between them for every non-staff visitor. A staff visitor's
  // answer is left unused in the cache; no staff page asks for it.
  const portalRead = load(UserService.method.getPortalContext, {});
  const registrationsRead = load(HackathonService.method.myRegistrations, {});
  // Settled below only for a non-staff visitor; a discarded read must not
  // surface as an unhandled rejection.
  registrationsRead.catch(() => undefined);
  // The dashboard, club and settings pages read the profile next, and a read
  // already in flight is shared. Started here it overlaps these two instead of
  // following them. A failure is the page's to report.
  prefetch(UserService.method.me, {});

  // A failed lookup (Go unreachable, say) must not take the whole portal down
  // with it: fall back to the browser asking, as it did before.
  const [session, portal] = await Promise.all([
    auth().catch(() => null),
    portalRead.catch(() => undefined),
  ]);
  let navFailed = !session?.user || !portal;
  let registrations: Awaited<typeof registrationsRead> | undefined;
  if (portal && !portal.isAdmin && !portal.isBugTester) {
    registrations = await registrationsRead.catch(() => {
      navFailed = true;
      return undefined;
    });
  }

  return {
    session: session?.user ? browserSession(session) : undefined,
    portal,
    registrations: registrations?.items,
    navFailed,
  };
}
