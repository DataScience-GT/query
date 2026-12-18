"use client";

import { useState } from "react";
import Link from "next/link";
import { ClubScannerTab } from "@/components/portal/ClubScannerTab";
import { EventOptions } from "@/components/portal/EventOptions";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { ScanAccess } from "@/components/portal/ScanAccess";
import { toDate } from "@/lib/rpc/time";
import { canViewAdmin, usePortalContext } from "@/lib/use-portal-context";
import { useQuery } from "@connectrpc/connect-query";

import { ClubEventService } from "@query/contract/gen/query/v1/club_event_pb";
import { adminPage, btnSecondary, fieldLabel, input } from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";

import { useNow } from "../../admin/use-now";

/**
 * The door of a club meeting: pick the event, then scan member passes or type
 * an email. It records club attendance only. Volunteers use this page too, so
 * nothing here needs staff access.
 */
export default function ClubScanPage() {
  const { data: portalContext } = usePortalContext();
  const [pickedId, setPickedId] = useState<string | null>(null);

  const { data: clubEvents, isPending } = useQuery(
    ClubEventService.method.list,
    undefined,
    {
      enabled: !!portalContext?.isScanner,
    },
  );
  const events = clubEvents?.items ?? [];

  // Until somebody picks, the event with its door open that is closest to now:
  // the one being run tonight. "open" is the server's word for a door that is
  // on and an event under a day old; a switch left on for a past event is not.
  const now = useNow().getTime();
  const nearest = events
    .flatMap((e) =>
      e.status === "open" && e.eventDate
        ? [{ id: e.id, at: toDate(e.eventDate).getTime() }]
        : [],
    )
    .sort((a, b) => Math.abs(a.at - now) - Math.abs(b.at - now))[0];
  const eventId = pickedId ?? nearest?.id ?? "";

  return (
    <ScanAccess>
      {/* The admin layout pads its pages; this route sits outside it, so the
          padding is added here to keep the same left edge. */}
      <div className="p-4 md:p-6">
        <main className={adminPage}>
          <PageHeader
            variant="admin"
            title="Club door scanner"
            dek="Check members in to a club event: scan their pass, or type their email."
          />

          <div className="max-w-2xl">
            <div className="max-w-sm">
              <label htmlFor="scan-club-event" className={fieldLabel}>
                Club event
              </label>
              <select
                id="scan-club-event"
                value={eventId}
                onChange={(e) => setPickedId(e.target.value)}
                className={`min-h-11 ${input}`}
              >
                <option value="">Select an event…</option>
                <EventOptions events={events} />
              </select>
            </div>

            <div className="mt-10 border-t border-[var(--border-subtle)] pt-8">
              {eventId ? (
                <ClubScannerTab eventId={eventId} />
              ) : isPending ? null : (
                <EmptyState
                  title="No club event is open for check-in"
                  action={
                    canViewAdmin(portalContext) ? (
                      <Link
                        href="/admin"
                        className={`${btnSecondary} min-h-11`}
                      >
                        Open check-in on Club events
                      </Link>
                    ) : undefined
                  }
                >
                  {canViewAdmin(portalContext)
                    ? "Open check-in for the meeting, then come back to scan passes."
                    : "Ask an organizer to open check-in for the meeting."}
                </EmptyState>
              )}
            </div>
          </div>
        </main>
      </div>
    </ScanAccess>
  );
}
