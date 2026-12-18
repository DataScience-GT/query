"use client";

import type { UpcomingEdition } from "@/lib/upcoming-edition.server";
import type { ReactNode } from "react";
import Link from "next/link";
import { StatusBadge } from "@/components/hackathon/StatusBadge";
import { hackathonSlug } from "@/lib/hackathon-slug";
import { useNextStep } from "@/lib/use-next-step";
import { useQuery } from "@connectrpc/connect-query";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { body, btnPrimary, meta, textLink } from "@query/ui/classes";

import { hlSectionTitle } from "./styles";

// The server page reads this edition from Go and hands it down as it is.
type Upcoming = UpcomingEdition;

/**
 * A signed-in visitor who already registered for this edition gets their
 * status and next step instead of the call to action in `children`.
 *
 * The next step is worked out against the viewer's own clock and reads up to
 * five more queries depending on the registration, so it stays in the browser.
 * The page mounts this only for a signed-in visitor and renders `children`
 * itself otherwise, which is also what shows while the registration loads.
 */
export function MyRegistration({
  event,
  children,
}: {
  event: Upcoming;
  children: ReactNode;
}) {
  const { data: myRegs } = useQuery(HackathonService.method.myRegistrations);
  // oxlint-disable-next-line react/purity
  const now = new Date();
  const myReg = myRegs?.items.find((r) => r.hackathonId === event.id);
  const { step: nextStep } = useNextStep({
    now,
    hackathon: event,
    registration: myReg,
  });

  if (!myReg) return children;

  return (
    <div className="space-y-4">
      <h2 className={hlSectionTitle}>Your registration</h2>
      <p className={body}>
        Your status: <StatusBadge status={myReg.registrationStatus} />
      </p>
      {/* A waiting or final state has nothing to click, so it is text: the
          label, which the detail leans on, and the detail. An action reads as
          a link. */}
      {nextStep &&
        (nextStep.passive ? (
          <div>
            <p className="text-[15px] font-semibold text-[var(--text-primary)]">
              {nextStep.label}
            </p>
            {nextStep.detail && (
              <p className={`mt-1 ${body}`}>{nextStep.detail}</p>
            )}
          </div>
        ) : (
          <p className={body}>
            Next step:{" "}
            <Link href={nextStep.href} className={textLink}>
              {nextStep.label}
            </Link>
            {nextStep.detail && (
              <span className={`mt-1 block ${meta}`}>{nextStep.detail}</span>
            )}
          </p>
        ))}
      <Link
        href={`/hackathons/${hackathonSlug(event.name)}`}
        className={`w-full sm:w-auto ${btnPrimary}`}
      >
        Open {event.name}
      </Link>
    </div>
  );
}
