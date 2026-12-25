"use client";

import type { HackathonNextStep } from "@/lib/hackathon-next-step";
import type { DateLike } from "@/lib/rpc/time";
import type { ReactNode } from "react";
import Link from "next/link";
import { formatDateRange } from "@/components/hackathon/date-range";
import { StepLink } from "@/components/hackathon/NextStepPanel";
import { StatusBadge } from "@/components/hackathon/StatusBadge";
import { FlowerBed } from "@/components/portal/page/FlowerBed";
import { Globe } from "@/components/portal/page/Globe";
import { registrationOpen } from "@/lib/hackathon-next-step";
import { hackathonSlug } from "@/lib/hackathon-slug";
import { monthDay } from "@/lib/venue-time";
import { ArrowRight, QrCode } from "lucide-react";

import { body, page, pillPrimary, status } from "@query/ui/classes";
import { Skeleton } from "@query/ui/Skeleton";

import { HomeRow } from "./HomeRow";

/** The registration Home is about: the one the person is acting on. */
export type HomeRegistration = {
  registrationStatus: string;
  team?: { name: string; currentMembers: number } | null;
  hackathon: { name: string; startDate: DateLike; endDate: DateLike };
};

/** An edition from the public list, for its venue and for what is open. */
export type HomeEdition = {
  id: string;
  name: string;
  status: string;
  location?: string | null;
  startDate?: DateLike;
  endDate?: DateLike;
  registrationDeadline?: DateLike | null;
};

const heroButton = `${pillPrimary} w-full md:min-h-[68px] md:w-auto md:px-8 md:text-xl`;

const textAction =
  "focus-visible:outline-accent inline-flex min-h-11 items-center gap-2 font-semibold text-[var(--text-primary)] focus-visible:outline-2 focus-visible:outline-offset-2";

const dates = (edition: { startDate?: DateLike; endDate?: DateLike }) =>
  edition.startDate && edition.endDate
    ? formatDateRange(edition.startDate, edition.endDate)
    : "";

const members = (count: number) =>
  `${count} ${count === 1 ? "member" : "members"}`;

const editionHref = (name: string, tab?: string) =>
  `/hackathons/${hackathonSlug(name)}${tab ? `?tab=${tab}` : ""}`;

/** The editions a person can still act on: open ones, then announced. */
export function offeredEditions(editions: HomeEdition[], now: Date) {
  return [
    ...editions.filter((e) => registrationOpen(e, now)),
    ...editions.filter((e) => e.status === "announced"),
  ];
}

/**
 * The hackathon side of Home: the edition as the headline, in the Hacklytics
 * look, with the one next thing to do. With `alone` (no club side) the rows
 * under it carry the team, the schedule and past editions.
 */
export function HackathonHome({
  alone,
  loading,
  registration,
  venue,
  nextStep,
  stepLoading,
  editions,
  pastRegistrations,
  now,
  footer,
}: {
  alone: boolean;
  loading: boolean;
  registration: HomeRegistration | undefined;
  /** The registered edition's venue, from the public list. */
  venue?: string | null;
  nextStep: HackathonNextStep | null;
  stepLoading: boolean;
  /** Every edition the viewer may see; `undefined` when the list was not read. */
  editions: HomeEdition[] | undefined;
  pastRegistrations: {
    id: string;
    name: string;
    status: string;
    slug: string;
  }[];
  now: Date;
  /** The last line of the rows, when `alone`. */
  footer?: ReactNode;
}) {
  // With nothing to act on, the headline is the first edition still to join.
  const [first, ...others] = registration
    ? []
    : offeredEditions(editions ?? [], now);
  const otherRows = others.map((edition) => (
    <HomeRow
      key={edition.id}
      href={editionHref(edition.name)}
      label={edition.status === "announced" ? "Opens soon" : "Open"}
      value={edition.name}
      note={dates(edition)}
    />
  ));

  return (
    <section
      aria-labelledby="hackathon-title"
      className="portal-bloom portal-bloom-top"
    >
      <div className="relative overflow-hidden">
        <div className="relative mx-auto w-full max-w-7xl px-5 pt-6 pb-4 sm:px-8 md:px-12 md:pt-14 lg:min-h-[41rem] lg:pb-32">
          <div className="relative z-10 flex flex-col items-start">
            {loading ? (
              <div className="w-full max-w-xl space-y-4">
                <Skeleton className="h-24 w-full rounded-[var(--radius-sm)]" />
                <Skeleton className="h-5 w-2/3 rounded-[var(--radius-sm)]" />
                <Skeleton className="h-14 w-56 rounded-full" />
              </div>
            ) : registration ? (
              <>
                <Title>{registration.hackathon.name}</Title>
                <Facts>
                  <StatusBadge status={registration.registrationStatus} />
                  <span>{dates(registration.hackathon)}</span>
                  {venue && (
                    <span className="text-[var(--text-secondary)]">
                      {venue}
                    </span>
                  )}
                </Facts>
                <div className="mt-8 w-full md:mt-9">
                  {stepLoading ? (
                    <Skeleton className="h-14 w-full rounded-full md:w-56" />
                  ) : (
                    <Action step={nextStep} />
                  )}
                </div>
              </>
            ) : first ? (
              <>
                <Title>{first.name}</Title>
                <Facts>
                  {first.status === "announced" && (
                    <span className={status("neutral")}>Opens soon</span>
                  )}
                  <span>{dates(first)}</span>
                  {first.location && (
                    <span className="text-[var(--text-secondary)]">
                      {first.location}
                    </span>
                  )}
                </Facts>
                {first.status !== "announced" && first.registrationDeadline && (
                  <p className="mt-2 text-base text-[var(--text-secondary)] md:text-lg">
                    Applications close {monthDay(first.registrationDeadline)}
                  </p>
                )}
                <Link
                  href={editionHref(first.name)}
                  className={`mt-8 md:mt-9 ${heroButton}`}
                >
                  {first.status === "announced"
                    ? "Join interest list"
                    : "Register"}
                </Link>
              </>
            ) : (
              <>
                <Title>Hackathons</Title>
                {editions && (
                  <Facts>
                    <span>No open hackathons</span>
                  </Facts>
                )}
                <Link href="/hackathons" className={`mt-8 ${heroButton}`}>
                  All hackathons
                </Link>
              </>
            )}
          </div>
          <Globe className="relative mx-auto mt-8 block w-[320px] max-w-full lg:absolute lg:right-9 lg:bottom-3 lg:mt-0 lg:w-[440px] xl:w-[560px]" />
        </div>
        <FlowerBed variant="hero" className="absolute inset-x-0 bottom-0" />
      </div>

      {!loading &&
        (alone ? (
          <div className={`${page} !pt-3`}>
            <ul>
              {registration && (
                <>
                  <HomeRow
                    href={editionHref(registration.hackathon.name, "TEAMS")}
                    label="Team"
                    value={registration.team?.name ?? "No team"}
                    note={
                      registration.team &&
                      members(registration.team.currentMembers)
                    }
                  />
                  <HomeRow
                    href={editionHref(registration.hackathon.name, "SCHEDULE")}
                    label="Schedule"
                    value={dates(registration.hackathon)}
                  />
                </>
              )}
              {otherRows}
              {pastRegistrations.map((past) => (
                <HomeRow
                  key={past.id}
                  href={`/hackathons/${past.slug}?tab=INFO`}
                  label="Past"
                  value={past.name}
                  note={<StatusBadge status={past.status} />}
                />
              ))}
            </ul>
            {footer}
          </div>
        ) : registration ? (
          <div className="mx-auto flex w-full max-w-7xl flex-col gap-4 px-5 py-5 sm:px-8 md:flex-row md:items-center md:justify-between md:px-12 md:py-6">
            <dl>
              <div className="flex justify-between gap-4 md:block">
                <dt className="text-[15px] text-[var(--text-subtle)]">Team</dt>
                <dd className="min-w-0 text-right font-semibold text-[var(--text-primary)] md:text-left md:text-[19px]">
                  {registration.team
                    ? `${registration.team.name}, ${members(registration.team.currentMembers)}`
                    : "No team"}
                </dd>
              </div>
            </dl>
            <Link
              href={editionHref(registration.hackathon.name)}
              className={textAction}
            >
              Details
              <ArrowRight
                aria-hidden="true"
                strokeWidth={1.8}
                className="text-accent h-5 w-5"
              />
            </Link>
          </div>
        ) : (
          others.length > 0 && <ul className={`${page} !py-3`}>{otherRows}</ul>
        ))}
    </section>
  );
}

function Title({ children }: { children: string }) {
  // The big size only fits a name that wraps above the globe. A longer name
  // is smaller and stays in the column left of it.
  const size =
    children.length > 16
      ? "text-[40px] md:text-[80px] lg:max-w-[28rem] lg:text-[64px] xl:max-w-[36rem] xl:text-[80px]"
      : "text-[48px] md:text-[96px] xl:text-[128px]";
  return (
    <h1
      id="hackathon-title"
      className={`portal-pixel [overflow-wrap:anywhere] text-[var(--text-primary)] ${size}`}
    >
      {children}
    </h1>
  );
}

function Facts({ children }: { children: ReactNode }) {
  return (
    <p className="mt-5 flex flex-col items-start gap-x-[22px] gap-y-1 text-base text-[var(--text-primary)] md:mt-6 md:flex-row md:flex-wrap md:items-center md:text-[19px] lg:max-w-[28rem] xl:max-w-[40rem]">
      {children}
    </p>
  );
}

// The one next thing. A step with nothing to act on reads as a status line.
function Action({ step }: { step: HackathonNextStep | null }) {
  if (!step) return null;
  if (step.passive) {
    return (
      <div className="max-w-md">
        {step.label && (
          <p className="text-[17px] font-semibold text-[var(--text-primary)]">
            {step.label}
          </p>
        )}
        {step.detail && <p className={`mt-1 ${body}`}>{step.detail}</p>}
      </div>
    );
  }
  return (
    <>
      <StepLink
        step={step}
        className={heroButton}
        icon={
          step.step === "pass" ? (
            <QrCode aria-hidden="true" strokeWidth={1.8} className="h-6 w-6" />
          ) : undefined
        }
      />
      {/* The judging room is a fact the button does not carry. */}
      {step.step === "judging" && step.detail && (
        <p className={`mt-3 ${body}`}>{step.detail}</p>
      )}
    </>
  );
}
