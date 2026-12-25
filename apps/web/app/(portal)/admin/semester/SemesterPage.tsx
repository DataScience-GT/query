"use client";

import type { ReactNode } from "react";
import Link from "next/link";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PageLoading } from "@/components/portal/page/PageLoading";
import { termLabel } from "@/lib/public-events";
import { errorText } from "@/lib/rpc/errors";
import { READ_ONLY_TITLE, useReadOnly } from "@/lib/use-portal-context";
import { longDate, venueDate, venueDayNumber } from "@/lib/venue-time";
import {
  createConnectQueryKey,
  useMutation,
  useQuery,
} from "@connectrpc/connect-query";
import { useQueryClient } from "@tanstack/react-query";
import { useSession } from "next-auth/react";

import { BootcampService } from "@query/contract/gen/query/v1/bootcamp_pb";
import { ClubProjectService } from "@query/contract/gen/query/v1/club_project_pb";
import { InitiativeService } from "@query/contract/gen/query/v1/initiative_pb";
import { SemesterService } from "@query/contract/gen/query/v1/semester_pb";
import { SubteamService } from "@query/contract/gen/query/v1/subteam_pb";
import { Alert } from "@query/ui/Alert";
import {
  adminPage,
  body,
  btnPrimary,
  btnSecondary,
  itemTitle,
  label,
  meta,
  sectionRule,
  sectionTitle,
  status as statusDot,
  textLink,
} from "@query/ui/classes";

import { useNow } from "../use-now";

/** The checklist stays on a new semester this long before it moves on. */
const SETUP_DAYS = 45;

const weekCount = (n: number) => `${n} ${n === 1 ? "week" : "weeks"}`;

// Copying and opening take the focus off their button, so the answer takes it.
const focusOnMount = (answer: HTMLParagraphElement | null) => answer?.focus();

/** One thing to get ready: where it stands and where to do it. */
function Step({
  title,
  done,
  state,
  answer,
  children,
}: {
  title: string;
  /** Absent when the page cannot tell. */
  done?: boolean;
  state: string;
  /** What came of pressing the step's own button. */
  answer?: ReactNode;
  children?: ReactNode;
}) {
  return (
    <li className="flex flex-col gap-3 border-b border-[var(--border-subtle)] py-4 sm:flex-row sm:items-center sm:justify-between sm:gap-8">
      <div className="min-w-0">
        <h3 className="text-[15px] font-semibold text-[var(--text-primary)]">
          {title}
        </h3>
        <p className="mt-1 flex flex-wrap items-baseline gap-x-3 gap-y-1">
          {done !== undefined && (
            <span className={statusDot(done ? "success" : "warning")}>
              {done ? "Done" : "To do"}
            </span>
          )}
          <span className={meta}>{state}</span>
        </p>
        {answer}
      </div>
      <div className="shrink-0">{children}</div>
    </li>
  );
}

function StepLink({ href, children }: { href: string; children: ReactNode }) {
  return (
    <Link href={href} className={`${textLink} min-h-11`}>
      {children}
    </Link>
  );
}

/** What an officer prepares for a semester. The change itself needs nobody. */
export default function SemesterPage({
  serverNow,
}: {
  /** The server render's clock, so hydration picks the same semester. */
  serverNow?: number;
}) {
  const { data: session, status } = useSession();
  const queryClient = useQueryClient();
  const readOnly = useReadOnly();
  const now = useNow(serverNow);
  const enabled = !!session;

  // The counts change on the Bootcamp page, so each visit reads them again.
  const semester = useQuery(SemesterService.method.get, undefined, {
    enabled,
    refetchOnMount: "always",
  });
  const current = semester.data?.current;
  const next = semester.data?.next;
  const justStarted =
    !!current?.startsAt &&
    venueDayNumber(now) - venueDayNumber(current.startsAt) < SETUP_DAYS;
  const target = justStarted ? current : next;

  // Only for the number on the copy button.
  const source = target?.workshops === 0 ? target.copyFrom : undefined;
  const sourceWeeks = useQuery(
    BootcampService.method.adminWorkshops,
    { term: source },
    { enabled: enabled && !!source },
  );
  const subteams = useQuery(SubteamService.method.adminList, undefined, {
    enabled,
  });
  const proposals = useQuery(
    InitiativeService.method.listProposals,
    undefined,
    { enabled },
  );
  const projects = useQuery(ClubProjectService.method.list, undefined, {
    enabled,
  });

  const setOpen = useMutation(ClubProjectService.method.setOpen, {
    // The switch also changes what the portal's own project pages answer.
    onSuccess: () =>
      Promise.all([
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: ClubProjectService.method.list,
            cardinality: undefined,
          }),
        }),
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: InitiativeService,
            cardinality: undefined,
          }),
        }),
      ]),
  });

  const copy = useMutation(SemesterService.method.copyBootcamp, {
    onSuccess: () =>
      Promise.all([
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: SemesterService.method.get,
            cardinality: undefined,
          }),
        }),
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: BootcampService.method.adminWorkshops,
            cardinality: undefined,
          }),
        }),
        queryClient.invalidateQueries({
          queryKey: createConnectQueryKey({
            schema: BootcampService.method.attendance,
            cardinality: undefined,
          }),
        }),
      ]),
  });

  if (status === "loading" || semester.isPending) {
    return <PageLoading variant="admin" />;
  }

  if (!current?.startsAt || !next?.startsAt || !target) {
    return (
      <main className={adminPage}>
        <PageHeader variant="admin" title="Semester" />
        <Alert>
          The semester did not load.
          {semester.error ? ` ${errorText(semester.error)}` : ""} Reload the
          page to try again.
        </Alert>
      </main>
    );
  }

  const { workshops, workshopsPublished, sessionsDated, recordings } = target;
  // A spring's weeks are the recordings of a fall, filed under that fall.
  const materialTerm = target.materialTerm || target.term;
  const spring = materialTerm !== target.term;
  const bootcampHref = `/admin/bootcamp?term=${materialTerm}`;
  const weeksToCopy = sourceWeeks.data?.items.length;
  const openSubteams = subteams.data?.items.filter(
    (subteam) => subteam.isOpen && subteam.archivedAt === undefined,
  ).length;
  const waiting = proposals.data?.items.length;
  // The projects' semester turns over before the portal's, so it is not always
  // the one this checklist is for.
  const season = projects.data;
  const seasonName = season ? termLabel(season.term) : undefined;
  const ready =
    season?.items.filter(
      (project) =>
        project.isPublished &&
        project.status !== "past" &&
        project.term === seasonName,
    ).length ?? 0;

  return (
    <main className={adminPage}>
      <PageHeader
        variant="admin"
        title="Semester"
        dek="The portal changes semester by itself. Nothing here has to be pressed for that to happen."
      />

      <dl className={`${sectionRule} grid gap-x-10 gap-y-6 md:grid-cols-2`}>
        <div>
          <dt className={label}>Now running</dt>
          <dd className={`${itemTitle} mt-1`}>
            {termLabel(current.term)}, since {venueDate(current.startsAt)}
          </dd>
        </div>
        <div>
          <dt className={label}>Next</dt>
          <dd className={`${itemTitle} mt-1`}>
            {termLabel(next.term)} starts by itself on {longDate(next.startsAt)}
          </dd>
        </div>
      </dl>
      <p className={`${body} mt-4 max-w-2xl`}>
        That switches the bootcamp people can add, the public bootcamp page and
        this semester&apos;s staff numbers. Memberships never reset, and files,
        attendance and past semesters stay.
      </p>

      <section className={`${sectionRule} mt-12`}>
        <h2 className={sectionTitle}>Get {termLabel(target.term)} ready</h2>
        {spring && target.startsAt && (
          <p className={`${body} mt-3 max-w-2xl`}>
            The spring bootcamp is the recordings of {termLabel(materialTerm)}.
            From {longDate(target.startsAt)} a week opens every week by itself.
          </p>
        )}

        {copy.error && (
          <Alert size={13} className="mt-3">
            {errorText(copy.error)}
          </Alert>
        )}
        {copy.data && (
          <p
            ref={focusOnMount}
            tabIndex={-1}
            className={`mt-3 ${statusDot("success")}`}
            role="status"
          >
            Copied {weekCount(copy.data.copied)} from{" "}
            {termLabel(copy.data.fromTerm)} as drafts.
          </p>
        )}

        <ul className="mt-4 border-t border-[var(--border-subtle)]">
          {spring ? (
            <>
              <Step
                title="Recordings"
                done={
                  workshopsPublished > 0 && recordings >= workshopsPublished
                }
                state={
                  workshopsPublished > 0
                    ? `${recordings} of ${workshopsPublished} ${workshopsPublished < workshops ? "published " : ""}fall weeks have a recording`
                    : "No fall week is published yet."
                }
              >
                <StepLink href={bootcampHref}>Bootcamp</StepLink>
              </Step>

              <Step
                title="Materials published"
                done={workshops > 0 && workshopsPublished >= workshops}
                state={
                  workshops > 0
                    ? `${workshopsPublished} of ${workshops} published`
                    : `${termLabel(materialTerm)} has no weeks.`
                }
              >
                <StepLink href={bootcampHref}>Bootcamp</StepLink>
              </Step>
            </>
          ) : (
            <>
              <Step
                title="Bootcamp weeks"
                done={workshops > 0}
                state={
                  workshops > 0
                    ? weekCount(workshops)
                    : target.copyFrom
                      ? "None yet. Copying brings week numbers and titles as drafts, with no files, recordings or dates."
                      : "None yet. Add them on the Bootcamp page."
                }
              >
                {workshops === 0 && target.copyFrom ? (
                  <button
                    type="button"
                    onClick={() => copy.mutate({ term: target.term })}
                    disabled={readOnly || copy.isPending}
                    title={readOnly ? READ_ONLY_TITLE : undefined}
                    className={`${btnPrimary} min-h-11`}
                  >
                    {copy.isPending
                      ? "Copying…"
                      : `Copy ${weeksToCopy ? weekCount(weeksToCopy) : "weeks"} from ${termLabel(target.copyFrom)}`}
                  </button>
                ) : (
                  <StepLink href={bootcampHref}>Bootcamp</StepLink>
                )}
              </Step>

              <Step
                title="Session dates"
                done={workshops > 0 && sessionsDated >= workshops}
                state={
                  workshops > 0
                    ? `${sessionsDated} of ${workshops} set`
                    : "Add the weeks first."
                }
              >
                <StepLink href={bootcampHref}>Bootcamp</StepLink>
              </Step>

              <Step
                title="Materials published"
                done={workshops > 0 && workshopsPublished >= workshops}
                state={
                  workshops > 0
                    ? `${workshopsPublished} of ${workshops} published. A week can wait until it is taught.`
                    : "Add the weeks first."
                }
              >
                <StepLink href={bootcampHref}>Bootcamp</StepLink>
              </Step>
            </>
          )}

          <Step
            title="Subteams open"
            done={openSubteams === undefined ? undefined : openSubteams > 0}
            state={
              openSubteams === undefined
                ? subteams.error
                  ? "Could not check."
                  : "Checking…"
                : openSubteams > 0
                  ? `${openSubteams} open to applications`
                  : "None open to applications"
            }
          >
            <StepLink href="/admin/subteams">Subteams</StepLink>
          </Step>

          <Step
            title="Club projects reviewed"
            done={waiting === undefined ? undefined : waiting === 0}
            state={
              waiting === undefined
                ? proposals.error
                  ? "Could not check."
                  : "Checking…"
                : waiting > 0
                  ? `${waiting} waiting for an answer`
                  : "No proposals waiting"
            }
          >
            <StepLink href="/admin/initiatives">Club projects</StepLink>
          </Step>

          <Step
            title={
              seasonName ? `${seasonName} club projects` : "New club projects"
            }
            done={season?.open}
            state={
              !season
                ? projects.error
                  ? "Could not check."
                  : "Checking…"
                : season.open
                  ? "Showing on the website and open to applications"
                  : `Hidden from the website and portal. ${
                      ready === 0
                        ? "None are ready yet."
                        : `${ready} ${ready === 1 ? "is" : "are"} ready.`
                    }`
            }
            answer={
              <>
                {setOpen.error && (
                  <Alert size={13} className="mt-2">
                    {errorText(setOpen.error)}
                  </Alert>
                )}
                {setOpen.data && (
                  <p
                    ref={focusOnMount}
                    tabIndex={-1}
                    className={`mt-2 ${statusDot("success")}`}
                    role="status"
                  >
                    {setOpen.data.open ? "Opened." : "Hidden again."} The
                    website catches up within about 10 minutes.
                  </p>
                )}
              </>
            }
          >
            {season && (
              <button
                type="button"
                onClick={() =>
                  setOpen.mutate({ term: season.term, open: !season.open })
                }
                disabled={readOnly || setOpen.isPending}
                title={readOnly ? READ_ONLY_TITLE : undefined}
                className={`${season.open ? btnSecondary : btnPrimary} min-h-11`}
              >
                {setOpen.isPending
                  ? "Saving…"
                  : season.open
                    ? "Hide again"
                    : `Open ${seasonName} projects`}
              </button>
            )}
          </Step>

          <Step
            title="Officers and roles"
            state="Check by hand: add new officers and end the roles of those who left."
          >
            {!readOnly && (
              <StepLink href="/admin/staff">Staff and roles</StepLink>
            )}
          </Step>
        </ul>
      </section>
    </main>
  );
}
