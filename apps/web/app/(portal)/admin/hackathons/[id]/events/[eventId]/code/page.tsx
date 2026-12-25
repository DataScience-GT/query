"use client";

import { useParams } from "next/navigation";
import {
  pointsLabel,
  venueRange,
  venueTime,
} from "@/components/hackathon/points/format";
import { BackLink } from "@/components/portal/page/BackLink";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { QRFrame } from "@/components/portal/page/QRFrame";
import { decodeHackathonParam } from "@/lib/hackathon-slug";
import { errorText } from "@/lib/rpc/errors";
import { toDate } from "@/lib/rpc/time";
import { useIsClient } from "@/lib/use-is-client";
import { useQuery } from "@connectrpc/connect-query";
import { Printer } from "lucide-react";
import { QRCodeSVG } from "qrcode.react";

import { HackathonCheckInService } from "@query/contract/gen/query/v1/hackathon_checkin_pb";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { SELF_CHECK_IN_LEAD_MS } from "@query/core";
import { adminPage, body, btnSecondary, status } from "@query/ui/classes";

const first = (value: string | string[] | undefined) =>
  Array.isArray(value) ? (value[0] ?? "") : (value ?? "");

// The portal's top bar sits under this screen, and browsers drop background
// colours when printing, so a printout would show it through. Printing keeps
// only the door screen.
const PRINT_ONLY_THIS = `@media print {
  body * { visibility: hidden; }
  #event-door-screen, #event-door-screen * { visibility: visible; }
  #event-door-screen { position: absolute; inset: 0; overflow: visible; }
}`;

/**
 * The door screen for one event: the poster QR, very large, that
 * opens the hacker's check-in. The QR is the only way in, so no code is shown. Meant for a projector
 * or a printout, so it covers the portal chrome. Polls so a rotation from the
 * Schedule tab replaces what is on the wall within seconds.
 */
export default function EventCodeDisplayPage() {
  const params = useParams();
  const hackathonParam = decodeHackathonParam(first(params?.id));
  const eventId = first(params?.eventId);
  const isClient = useIsClient();

  const hackathon = useQuery(HackathonService.method.getById, {
    id: hackathonParam,
  });
  const display = useQuery(
    HackathonCheckInService.method.getEventCheckInCode,
    { hackathonId: hackathon.data?.id ?? "", eventId },
    { enabled: !!hackathon.data, refetchInterval: 10_000 },
  );

  // Back to the Schedule tab the code was made on, not the default tab.
  const backHref = `/admin/hackathons/${hackathonParam}#schedule`;

  if (hackathon.isLoading || (hackathon.data && display.isLoading)) {
    return <PageLoading variant="admin" />;
  }

  const event = display.data;
  if (!event?.startTime || !event.endTime) {
    const error = hackathon.error ?? display.error;
    return (
      <main className={adminPage}>
        <PageHeader
          variant="admin"
          back={{ href: backHref, label: "Schedule" }}
          title="Door screen unavailable"
          dek={
            (error ? errorText(error) : "") || "This event could not be found."
          }
        />
      </main>
    );
  }

  // The last poll's time, not the render's: it moves every 10s with the poll
  // and keeps the render pure.
  const now = display.dataUpdatedAt;
  const opensAt = toDate(event.startTime).getTime() - SELF_CHECK_IN_LEAD_MS;
  const phase =
    now < opensAt
      ? "early"
      : now > toDate(event.endTime).getTime()
        ? "ended"
        : "open";

  const code = event.checkInCode;
  const checkInUrl =
    code && isClient
      ? `${window.location.origin}/hackathons/${event.hackathonId}/checkin?code=${code}`
      : null;

  return (
    // Paper is white and ink is black whatever the theme, so the tokens are
    // redefined for print rather than every element getting a print colour.
    <div
      id="event-door-screen"
      className="fixed inset-0 z-50 overflow-y-auto bg-[var(--bg-primary)] text-[var(--text-primary)] print:[--bg-primary:#ffffff] print:[--text-muted:#333333] print:[--text-primary:#000000] print:[--text-secondary:#000000]"
    >
      <style>{PRINT_ONLY_THIS}</style>
      <div className="flex min-h-full flex-col px-6 py-6 md:px-12 md:py-10">
        <nav className="flex items-center justify-between gap-4 print:hidden">
          <BackLink href={backHref} label="Schedule" />
          <button
            type="button"
            onClick={() => window.print()}
            className={btnSecondary}
          >
            <Printer size={16} strokeWidth={1.75} aria-hidden="true" />
            Print
          </button>
        </nav>

        <main className="flex flex-1 flex-col items-center justify-center py-8 text-center">
          <p className="text-[clamp(1rem,2vw,1.75rem)] text-[var(--text-muted)] tabular-nums">
            {venueRange(toDate(event.startTime), toDate(event.endTime))} ·{" "}
            {event.location}
          </p>
          <h1 className="mt-2 max-w-5xl font-[family-name:var(--font-display)] text-[clamp(2.25rem,6vw,5rem)] leading-[1.02] font-semibold tracking-[-0.025em] text-balance text-[var(--text-primary)]">
            {event.name}
          </h1>

          {code ? (
            // QR only: the code behind it is never printed on the screen.
            <div className="mt-[4vh] flex flex-col items-center gap-[3vh]">
              {checkInUrl && (
                <QRFrame size="lg">
                  <QRCodeSVG
                    value={checkInUrl}
                    size={512}
                    level="M"
                    fgColor="#000000"
                    bgColor="#ffffff"
                    title={`Check in to ${event.name}`}
                    className="h-auto w-[min(78vw,46vh)] lg:w-[min(36vw,40vh)]"
                  />
                </QRFrame>
              )}
              <p className="mx-auto max-w-xl text-[clamp(1rem,1.8vw,1.5rem)] text-[var(--text-secondary)]">
                Scan with your phone camera to check in.
              </p>
            </div>
          ) : (
            <p className={`mt-10 max-w-xl ${body}`}>
              This event has no check-in QR yet. Make one from the event on the
              Schedule tab; it appears here within ten seconds.
            </p>
          )}

          <p className="mt-[5vh] flex flex-wrap items-center justify-center gap-x-5 gap-y-2 text-[clamp(0.9rem,1.4vw,1.25rem)]">
            {event.points > 0 && (
              <span className="text-[var(--text-primary)]">
                Worth {pointsLabel(event.points)}
              </span>
            )}
            {!event.selfCheckIn ? (
              <span className={`${status("warning")} print:hidden`}>
                Self check-in is off, so this QR is refused. Turn it on in the
                Schedule tab.
              </span>
            ) : phase === "early" ? (
              <span className={status("neutral")}>
                Opens at {venueTime(new Date(opensAt))}
              </span>
            ) : phase === "ended" ? (
              <span className={status("danger")}>
                This event has ended; the QR no longer works.
              </span>
            ) : (
              <span className={`${status("success")} print:hidden`}>
                Taking check-ins until {venueTime(toDate(event.endTime))}
              </span>
            )}
          </p>
        </main>
      </div>
    </div>
  );
}
