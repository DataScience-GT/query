"use client";

import type { ReactNode } from "react";
import { body, itemTitle } from "@query/ui/classes";
import { Skeleton } from "@query/ui/Skeleton";
import { CheckInPass } from "@/components/portal/CheckInPass";
import { volunteerPassPayload } from "@/components/admin/hackathons/points/pass";
import { useQuery } from "@connectrpc/connect-query";
import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";

/**
 * The check-in desks for one edition, held shut for a volunteer until an
 * organizer has checked them in. The server refuses every one of their calls
 * until then; this says why and shows the pass to scan, so the desk is not a
 * wall of errors. Everyone else passes straight through. The shift is polled
 * while locked, so the desk opens by itself once they are in.
 */
export function ShiftGate({
  hackathonId,
  children,
}: {
  hackathonId: string;
  children: ReactNode;
}) {
  const shift = useQuery(
    HackathonCheckInService.method.myShift,
    { hackathonId },
    {
      refetchInterval: (query) =>
        query.state.data?.gated && !query.state.data.checkedIn ? 10_000 : false,
    },
  );

  if (shift.isPending) return <Skeleton className="h-24 w-full max-w-md" />;

  if (!shift.data?.gated || shift.data.checkedIn) return <>{children}</>;

  const passId = shift.data.approved ? shift.data.applicationId : null;
  return (
    <div className="w-full max-w-md">
      <h2 className={itemTitle}>You&apos;re not checked in yet</h2>
      <p role="status" className={`mt-2 ${body}`}>
        {passId
          ? "Show this pass to an organizer at the registration desk. This desk opens as soon as they check you in, so you can leave it open."
          : "You have no approved volunteer application for this hackathon, so you can't staff it yet. Ask an organizer."}
      </p>
      {passId && (
        <div className="mt-6">
          <CheckInPass
            value={volunteerPassPayload(hackathonId, passId)}
            label="Your volunteer check-in pass"
          />
        </div>
      )}
    </div>
  );
}
