"use client";

import type { HackathonNextStep } from "@/lib/hackathon-next-step";
import type { DateLike } from "@/lib/rpc/time";
import Link from "next/link";
import { formatDateRange } from "@/components/hackathon/date-range";
import { NextStepButton } from "@/components/hackathon/NextStepPanel";
import { StatusBadge } from "@/components/hackathon/StatusBadge";
import { Panel, panelAction } from "@/components/portal/page/Panel";
import { registrationOpen } from "@/lib/hackathon-next-step";
import { hackathonSlug } from "@/lib/hackathon-slug";
import { venueFormat } from "@/lib/venue-time";

import {
  body,
  btnPrimary,
  btnSecondary,
  label,
  meta,
  status,
} from "@query/ui/classes";
import { EmptyState } from "@query/ui/EmptyState";
import { Skeleton } from "@query/ui/Skeleton";

/** The registration this panel is about: the one the person is acting on. */
export type PanelRegistration = {
  registrationStatus: string;
  team?: { name: string; currentMembers: number } | null;
  hackathon: {
    name: string;
    startDate: DateLike;
    endDate: DateLike;
  };
};

/** An edition from the public list, for its venue and for the Register list. */
export type PanelEdition = {
  id: string;
  name: string;
  status: string;
  location?: string | null;
  startDate?: DateLike;
  endDate?: DateLike;
  registrationDeadline?: DateLike | null;
};

const when = (hackathon: { startDate: DateLike; endDate: DateLike }) =>
  formatDateRange(hackathon.startDate, hackathon.endDate);

/** "Dec 17 – 19, 2026 · Klaus Advanced Computing Building" */
const whenAndWhere = (
  edition: { startDate?: DateLike; endDate?: DateLike },
  venue?: string | null,
) =>
  [
    edition.startDate && edition.endDate
      ? when({ startDate: edition.startDate, endDate: edition.endDate })
      : null,
    venue,
  ]
    .filter(Boolean)
    .join(" · ");

/**
 * Hackathon half of Home. Someone with a registration sees it and their one
 * next step; a newcomer sees the editions they can register for. Nothing here
 * mentions the club.
 */
export function HackathonPanel({
  loading,
  registration,
  projectSubmitted,
  venue,
  nextStep,
  stepLoading,
  editions,
  pastRegistrations,
  now,
}: {
  loading: boolean;
  registration: PanelRegistration | undefined;
  /** A project is filed for this registration (a draft does not count). */
  projectSubmitted: boolean;
  /** The registered edition's venue, from the public list. */
  venue?: string | null;
  nextStep: HackathonNextStep | null;
  stepLoading: boolean;
  /** Every edition the viewer may see, for the newcomer's Register list. */
  editions: PanelEdition[];
  pastRegistrations: {
    id: string;
    name: string;
    status: string;
    slug: string;
  }[];
  now: Date;
}) {
  return (
    <Panel id="hackathon" title="Hackathon">
      {loading ? (
        <div className="space-y-3">
          <Skeleton className="h-6 w-2/3 rounded-[var(--radius-sm)]" />
          <Skeleton className="h-4 w-1/2 rounded-[var(--radius-sm)]" />
          <Skeleton className="h-11 w-full rounded-[var(--radius-sm)]" />
        </div>
      ) : registration ? (
        <Registered
          registration={registration}
          projectSubmitted={projectSubmitted}
          venue={venue}
          nextStep={nextStep}
          stepLoading={stepLoading}
        />
      ) : (
        <Newcomer editions={editions} now={now} />
      )}

      {!loading && pastRegistrations.length > 0 && (
        <div className="mt-5 border-t border-[var(--border-subtle)] pt-4">
          <h3 className={label}>Past hackathons</h3>
          <ul className="mt-1">
            {pastRegistrations.map((past) => (
              <li key={past.id}>
                <Link
                  href={`/hackathons/${past.slug}?tab=INFO`}
                  className="flex min-h-11 items-center justify-between gap-4 text-[15px] font-semibold text-[var(--text-primary)] hover:underline"
                >
                  <span className="min-w-0 truncate">{past.name}</span>
                  <StatusBadge status={past.status} />
                </Link>
              </li>
            ))}
          </ul>
        </div>
      )}
    </Panel>
  );
}

function Registered({
  registration,
  projectSubmitted,
  venue,
  nextStep,
  stepLoading,
}: {
  registration: PanelRegistration;
  projectSubmitted: boolean;
  venue?: string | null;
  nextStep: HackathonNextStep | null;
  stepLoading: boolean;
}) {
  const { hackathon, team } = registration;
  const admitted =
    registration.registrationStatus === "approved" ||
    registration.registrationStatus === "checked_in";
  const slug = hackathonSlug(hackathon.name);

  return (
    <>
      <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
        <h3 className="min-w-0 text-[17px] font-semibold text-[var(--text-primary)]">
          {hackathon.name}
        </h3>
        <StatusBadge status={registration.registrationStatus} />
      </div>
      <p className={`mt-1 ${meta}`}>{whenAndWhere(hackathon, venue)}</p>

      <dl className="mt-5 grid grid-cols-2 gap-4 border-t border-[var(--border-subtle)] pt-5">
        <div className={admitted ? "" : "col-span-2"}>
          <dt className={label}>Team</dt>
          <dd className="mt-0.5 text-[15px] text-[var(--text-primary)]">
            {team ? team.name : "No team yet"}
            {team && (
              <span className={`block ${meta}`}>
                {team.currentMembers}{" "}
                {team.currentMembers === 1 ? "member" : "members"}
              </span>
            )}
          </dd>
        </div>
        {admitted && (
          <div>
            <dt className={label}>Project</dt>
            <dd className="mt-0.5 text-[15px] text-[var(--text-primary)]">
              {projectSubmitted ? "Submitted" : "Not submitted yet"}
            </dd>
          </div>
        )}
      </dl>

      <div className="mt-5">
        {stepLoading ? (
          <Skeleton className="h-11 w-full rounded-[var(--radius-sm)]" />
        ) : nextStep?.passive ? (
          // The detail leans on the label ("It shows on the Judging tab..."),
          // so both are shown.
          <div>
            <p className="text-[15px] font-semibold text-[var(--text-primary)]">
              {nextStep.label}
            </p>
            {nextStep.detail && (
              <p className={`mt-1 ${body}`}>{nextStep.detail}</p>
            )}
          </div>
        ) : nextStep ? (
          <NextStepButton step={nextStep} />
        ) : null}
      </div>

      <Link href={`/hackathons/${slug}`} className={`mt-1 ${panelAction}`}>
        View hackathon details
      </Link>
    </>
  );
}

/**
 * Nobody is registered for a current edition: show what they can register
 * for, not an empty list. Open editions lead; the first one gets the filled
 * button.
 */
function Newcomer({ editions, now }: { editions: PanelEdition[]; now: Date }) {
  const open = editions.filter((e) => registrationOpen(e, now));
  const soon = editions.filter((e) => e.status === "announced");

  if (open.length === 0 && soon.length === 0) {
    return (
      <EmptyState
        title="No hackathons are open right now"
        action={
          <Link href="/hackathons" className={`min-h-11 ${btnSecondary}`}>
            Browse hackathons
          </Link>
        }
      >
        New events show up here when they&apos;re announced.
      </EmptyState>
    );
  }

  return (
    <>
      <ul className="space-y-5">
        {open.map((edition, i) => (
          <li key={edition.id}>
            <h3 className="text-[17px] font-semibold text-[var(--text-primary)]">
              {edition.name}
            </h3>
            <p className={`mt-1 ${meta}`}>
              {whenAndWhere(edition, edition.location)}
              {edition.registrationDeadline
                ? ` · Applications close ${closes(edition.registrationDeadline)}`
                : ""}
            </p>
            <Link
              href={`/hackathons/${hackathonSlug(edition.name)}`}
              className={`mt-4 min-h-11 w-full ${i === 0 ? btnPrimary : btnSecondary}`}
            >
              Register
            </Link>
          </li>
        ))}
        {soon.map((edition) => (
          <li key={edition.id}>
            <div className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1">
              <h3 className="text-[17px] font-semibold text-[var(--text-primary)]">
                {edition.name}
              </h3>
              <span className={status("neutral")}>Opens soon</span>
            </div>
            <p className={`mt-1 ${meta}`}>
              {whenAndWhere(edition, edition.location)}
            </p>
            <Link
              href={`/hackathons/${hackathonSlug(edition.name)}`}
              className={`mt-4 min-h-11 w-full ${btnSecondary}`}
            >
              Join the interest list
            </Link>
          </li>
        ))}
      </ul>
      <Link href="/hackathons" className={`mt-1 ${panelAction}`}>
        All hackathons
      </Link>
    </>
  );
}

const closes = (deadline: DateLike) =>
  venueFormat(deadline, { month: "short", day: "numeric" });
