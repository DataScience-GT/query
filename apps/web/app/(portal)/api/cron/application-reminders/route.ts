import { forward } from "@/lib/rpc/forward";

/**
 * The daily sweep that takes the Discord volunteer role back from volunteers
 * whose term has run out, the daily cleanup of old data, dated judge approvals,
 * reminders to accept a spot and, on Mondays, the nudge to finish an
 * application. App Hosting has no
 * scheduler, so Cloud
 * Scheduler (set up separately, docs/features/hackathons.md) posts here daily
 * with the shared secret, and the work is
 * Go's: `POST /cron/application-reminders` checks the `CRON_SECRET` bearer, limits
 * an address to ten calls an hour and runs its five jobs.
 *
 * The bearer is the one header passed on. Without `CRON_SECRET` on the Go service
 * the answer is 404, as if the route did not exist, and a wrong or missing token is
 * a 401, both Go's.
 *
 * Node runtime and never cached: every call has to do the work.
 */
export const runtime = "nodejs";
export const dynamic = "force-dynamic";

export function POST(req: Request) {
  return forward(req, "/cron/application-reminders", {
    headers: ["authorization"],
  });
}
