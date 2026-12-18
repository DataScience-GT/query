import type { KnownSession } from "@/components/hackathon/InterestForm";
import type { UpcomingEdition } from "@/lib/upcoming-edition.server";
import Link from "next/link";
import { FlowerBed } from "@/components/hackathon/FlowerBed";
import { InterestForm } from "@/components/hackathon/InterestForm";
import { PageHeader } from "@/components/portal/page/PageHeader";
import { PrefetchedPage } from "@/components/portal/PrefetchedPage";
import { firstParagraph } from "@/lib/first-paragraph";
import { hackathonSlug } from "@/lib/hackathon-slug";
import { nextStepReads } from "@/lib/next-step-reads.server";
import { load } from "@/lib/rpc/server";
import { toDate } from "@/lib/rpc/time";
import { loadUpcomingEdition } from "@/lib/upcoming-edition.server";
import { VENUE_TZ } from "@/lib/venue-time";

import { auth } from "@query/auth";
import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";
import { ORG_SHORT } from "@query/core";
import {
  body,
  btnPrimary,
  btnSecondary,
  label,
  mastRule,
  meta,
  page,
  textLink,
} from "@query/ui/classes";

import { MyRegistration } from "./MyRegistration";
import { RetryButton } from "./RetryButton";
import { hlSectionTitle } from "./styles";

/**
 * The public landing page for an edition that has been announced but is not yet
 * taking registrations, plus the interest form.
 *
 * Lives inside the (portal) route group so it inherits the tRPC and session
 * providers, which are mounted only there — but it is NOT an authenticated
 * page. A signed-out stranger is the entire audience, so everything above the
 * form renders on the server without a session and the sidebar is suppressed
 * for it in PortalWrapper. Only the interest form and, for a signed-in
 * visitor, their registration status run in the browser.
 *
 * The form writes against this edition's id (from getUpcoming), not a
 * singleton. The same component is mounted on the edition page so joining
 * from either place lands on the same row.
 */

/**
 * Dates are rendered from a fixed locale and an explicit time zone rather than
 * the viewer's. The event happens in Atlanta; showing somebody in Singapore
 * their own local rendering of the start date is how a hackathon appears to
 * begin on the wrong day.
 */
const rangeFormat = new Intl.DateTimeFormat("en-US", {
  month: "long",
  day: "numeric",
  year: "numeric",
  timeZone: VENUE_TZ,
});
const formatRange = (start: Date, end: Date) =>
  rangeFormat.formatRange(start, end);

/** Same fixed time zone, and the time as well — a deadline is a moment. */
const formatDeadline = (deadline: Date) =>
  deadline.toLocaleString("en-US", {
    month: "long",
    day: "numeric",
    hour: "numeric",
    minute: "2-digit",
    timeZoneName: "short",
    timeZone: VENUE_TZ,
  });

/**
 * The sidebar is suppressed here, so the page carries its own masthead: the
 * Hacklytics wordmark (linking to the event site) and who runs it.
 */
function Masthead({ signedIn }: { signedIn: boolean }) {
  return (
    <div className={`flex items-center justify-between gap-4 ${mastRule}`}>
      <a
        href="https://hacklytics.io"
        className="inline-flex min-h-11 items-center font-[family-name:var(--font-display)] text-[18px] leading-none font-bold text-[var(--text-primary)]"
      >
        Hacklytics
      </a>
      <span className={`flex items-center gap-4 ${meta}`}>
        <span>by {ORG_SHORT}</span>
        <Link
          href={signedIn ? "/dashboard" : "/"}
          className="inline-flex min-h-11 items-center font-semibold text-[var(--text-primary)] hover:underline"
        >
          {ORG_SHORT} portal
        </Link>
      </span>
    </div>
  );
}

type Upcoming = UpcomingEdition;

/** What a visitor with no registration is offered, by where the edition is. */
function CallToAction({
  event,
  session,
}: {
  event: Upcoming;
  session: KnownSession;
}) {
  // This page is the only public entrance to the hackathon, so it has to keep
  // working past the moment registration opens — before, it collected the
  // interest list; after, it points at the registration itself.
  if (event.registrationOpen) {
    return (
      <div className="space-y-4">
        <h2 className={hlSectionTitle}>Apply for {event.name}</h2>
        <p className={body}>
          {event.registrationDeadline
            ? `Applications close ${formatDeadline(toDate(event.registrationDeadline))}.`
            : "Applications are reviewed as they arrive."}
        </p>
        <Link
          href={`/hackathons/${hackathonSlug(event.name)}`}
          className={`w-full sm:w-auto ${btnPrimary}`}
        >
          Register
        </Link>
      </div>
    );
  }

  if (event.status === "announced") {
    return (
      <InterestForm
        hackathonId={event.id}
        callbackPath="/hacklytics"
        serverSession={session}
      />
    );
  }

  // The interest list only takes sign-ups before registration opens;
  // offering it afterwards ended in an error on submit.
  return (
    <div className="space-y-4">
      <h2 className={hlSectionTitle}>
        {event.status === "in_progress"
          ? "Happening now"
          : event.status === "completed"
            ? "This edition has ended"
            : "Registration has closed"}
      </h2>
      <p className={body}>
        {event.status === "in_progress"
          ? "Registered hackers can find their schedule, team and check-in pass on the event page."
          : event.status === "completed"
            ? "The projects and the results, once they are published, are on the event page."
            : "If you applied, your status is on the event page."}
      </p>
      <Link
        href={`/hackathons/${hackathonSlug(event.name)}${event.status === "completed" ? "?tab=RESULTS" : ""}`}
        className={btnSecondary}
      >
        {event.status === "completed"
          ? "See the results"
          : "Go to the event page"}
      </Link>
    </div>
  );
}

export default async function HacklyticsPage() {
  // The transport sends the visitor's own address, so getUpcoming's rate limit
  // does not draw on one shared "unknown" bucket.
  const session = await auth().catch(() => null);
  const userId = session?.user?.id;
  let event: Upcoming | undefined;
  let failed = false;
  try {
    event = await loadUpcomingEdition();
  } catch (error) {
    failed = true;
    console.error("[hacklytics] could not load the next hackathon:", error);
  }

  if (failed) {
    return (
      <main className={page}>
        <Masthead signedIn={Boolean(userId)} />
        <div className="mt-12">
          <PageHeader
            title="Hacklytics"
            dek="We could not load the next hackathon just now. Check your connection and try again."
          />
          <RetryButton />
        </div>
      </main>
    );
  }

  // Nothing announced. Said plainly rather than left as an empty page or a
  // date invented to fill the space.
  if (!event) {
    return (
      <main className={page}>
        <Masthead signedIn={Boolean(userId)} />
        <div className="mt-12">
          <PageHeader
            title="Hacklytics"
            kicker="Nothing announced yet"
            dek={`The next Hacklytics has not been announced. Follow ${ORG_SHORT} and it will show up here first.`}
          />
        </div>
        <FlowerBed />
      </main>
    );
  }

  const knownSession = userId
    ? { user: { email: session?.user?.email } }
    : null;
  const offer = <CallToAction event={event} session={knownSession} />;

  return (
    <main className={page}>
      <Masthead signedIn={Boolean(userId)} />

      <div className="mt-12">
        <PageHeader
          title={event.name}
          kicker={
            event.registrationOpen
              ? "Registration is open"
              : event.status === "in_progress"
                ? "The hackathon is under way"
                : event.status === "completed"
                  ? "The hackathon has ended"
                  : event.status === "open" || event.status === "closed"
                    ? "Registration has closed"
                    : "Registration opens soon"
          }
          dek={
            event.description ? firstParagraph(event.description) : undefined
          }
        />
      </div>

      <section className="border-t border-[var(--border-subtle)] pt-6">
        {userId ? (
          <PrefetchedPage
            reads={async () => {
              const { items } = await load(
                HackathonService.method.myRegistrations,
                {},
              );
              const reg = items.find((r) => r.hackathonId === event.id);
              if (reg) nextStepReads(event, reg.registrationStatus);
            }}
          >
            <MyRegistration event={event}>{offer}</MyRegistration>
          </PrefetchedPage>
        ) : (
          <>
            {offer}
            <Link
              href="/login?callbackUrl=/hacklytics"
              className={`mt-6 w-full sm:w-auto ${btnSecondary}`}
            >
              Sign in to see your pass
            </Link>
          </>
        )}
      </section>

      <dl className="mt-12 grid grid-cols-1 gap-5 border-t border-[var(--border-subtle)] pt-8 sm:grid-cols-3">
        <div>
          <dt className={label}>When</dt>
          <dd className="mt-1 text-[15px] text-[var(--text-primary)]">
            {formatRange(toDate(event.startDate), toDate(event.endDate))}
          </dd>
        </div>
        {event.location ? (
          <div>
            <dt className={label}>Where</dt>
            <dd className="mt-1 text-[15px] text-[var(--text-primary)]">
              {event.location}
            </dd>
          </div>
        ) : null}
        {event.theme ? (
          <div>
            <dt className={label}>Theme</dt>
            <dd className="mt-1 text-[15px] text-[var(--text-primary)]">
              {event.theme}
            </dd>
          </div>
        ) : null}
      </dl>

      {event.websiteUrl ? (
        <a href={event.websiteUrl} className={`mt-10 ${textLink}`}>
          More about {event.name}
        </a>
      ) : null}

      <FlowerBed />
    </main>
  );
}
