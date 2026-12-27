"use client";

import type { PassBloom } from "@/components/hackathon/BloomPass";
import type { DateLike } from "@/lib/rpc/time";
import { BloomPass, wholePixels } from "@/components/hackathon/BloomPass";
import { checkInQrValue } from "@/components/hackathon/PassPreview";
import { QRFrame } from "@/components/portal/page/QRFrame";
import { RaisedCard } from "@/components/portal/page/RaisedCard";
import { venueDayNumber } from "@/lib/venue-time";
import { useQuery } from "@connectrpc/connect-query";
import { Lock } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";

import { HackathonContentService } from "@query/contract/gen/query/v1/hackathon_content_pb";
import { Alert } from "@query/ui/Alert";
import { body, btnSecondary, meta } from "@query/ui/classes";
import { Skeleton } from "@query/ui/Skeleton";

/**
 * A registered hacker's check-in pass, full size: what gets scanned at the
 * door, at meals and at workshops.
 */
export function PassCard({
  hackathonId,
  startDate,
  endDate,
  bloom,
  className = "",
}: {
  hackathonId: string;
  startDate: DateLike;
  endDate: DateLike;
  /** A Hacklytics hacker's own flower: it themes the pass. */
  bloom?: PassBloom | null;
  className?: string;
}) {
  const { data, isLoading, isError, refetch } = useQuery(
    HackathonContentService.method.myParticipantRecord,
    { hackathonId },
    {
      // An accepted hacker is waiting on the door scan. While the event
      // runs, re-read so the pass flips to checked in without a reload.
      refetchInterval: (query) => {
        // Day granularity, on the venue's calendar: the last day counts all day.
        const today = venueDayNumber(new Date());
        return query.state.data?.value?.registrationStatus === "approved" &&
          venueDayNumber(startDate) <= today &&
          today <= venueDayNumber(endDate)
          ? 30_000
          : false;
      },
    },
  );
  const myRecord = data?.value;

  // Only accepted participants get a pass. Pending and waitlisted registrations
  // are not admitted yet, so the scanner would reject their code anyway.
  const isAccepted =
    myRecord?.registrationStatus === "approved" ||
    myRecord?.registrationStatus === "checked_in";

  const qrData =
    myRecord && isAccepted ? checkInQrValue(hackathonId, myRecord.id) : null;

  // The status chip above says why.
  const passPlaceholder =
    myRecord?.registrationStatus === "rejected" ? "No pass" : "No pass yet";

  return (
    <section
      aria-label="Your check-in pass"
      className={`w-full max-w-[404px] ${className}`}
    >
      {isLoading ? (
        // Same box as the pass, so it does not flash "No pass yet" before the
        // record arrives.
        <Skeleton className="aspect-square w-full rounded-[10px]" />
      ) : isError && !data ? (
        <RaisedCard>
          <div className="flex flex-col items-start gap-4">
            <Alert>Couldn&apos;t load your pass</Alert>
            <button
              type="button"
              onClick={() => refetch()}
              className={btnSecondary}
            >
              Try again
            </button>
          </div>
        </RaisedCard>
      ) : qrData && bloom ? (
        <BloomPass value={qrData} bloom={bloom} />
      ) : qrData ? (
        <QRFrame fit={false} className="md:p-6">
          <QRCodeSVG
            ref={wholePixels}
            value={qrData}
            size={240}
            level="M"
            fgColor="#000000"
            bgColor="#ffffff"
            className="mx-auto block h-auto w-full"
          />
        </QRFrame>
      ) : (
        <RaisedCard>
          <p className={`flex items-start gap-2 ${body}`}>
            <Lock
              size={16}
              strokeWidth={1.75}
              aria-hidden="true"
              className="mt-1 shrink-0 text-[var(--text-subtle)]"
            />
            {passPlaceholder}
          </p>
        </RaisedCard>
      )}

      {myRecord && (
        <p className={`mt-3 ${meta}`}>
          Shirt size {myRecord.shirtSize || "not set"}
        </p>
      )}
    </section>
  );
}
