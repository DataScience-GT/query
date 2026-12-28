import type { Metadata } from "next";
import Link from "next/link";
import databricksFall from "@/assets/images/photos/databricks-fall-2025.jpg";
import PublicPage from "@/components/PublicPage";
import {
  Block,
  ButtonLink,
  TextLink,
  TYPE,
} from "@/components/PublicPage/parts";
import { loadBootcampSessions } from "@/lib/bootcamp-sessions.server";
import { startOfEasternDay } from "@/lib/eastern-time";
import { PAST_EVENTS } from "@/lib/past-events";
import {
  bootcampBreakNote,
  eventDateParts,
  eventWhenWhere,
  recordingsFrom,
  recordingsNote,
  splitByDay,
} from "@/lib/public-events";
import { lastGood, publicClient, unreachable } from "@/lib/rpc/public";
import { toDate } from "@/lib/rpc/time";
import { SHARE } from "@/lib/share";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";

import { PublicSiteService } from "@query/contract/gen/query/v1/public_site_pb";

export const metadata: Metadata = {
  title: "Events",
  description:
    "Upcoming DS meetings, workshops and talks at Georgia Tech, open to members.",
  alternates: { canonical: "/events" },
  openGraph: {
    ...SHARE,
    title: "Events | DS@GT",
    description:
      "Upcoming DS meetings, workshops and talks at Georgia Tech, open to members.",
  },
};

/**
 * The club's upcoming events.
 *
 * This page said "No upcoming events scheduled" no matter what was in the
 * database — `events.list` had no caller anywhere, so club events existed only
 * for whoever was standing in front of the QR code.
 *
 * Read on the server from Go: this page's whole audience is people who are not
 * signed in, so it carries no caller.
 */
// Bootcamp sessions share this table and are listed on /bootcamp, which is why
// every query below filters on bootcamp_term being null.
// Per request: a build cannot reach Go, so a prerendered copy would be empty.
export const dynamic = "force-dynamic";

// From the start of today, so an event running this afternoon counts as
// upcoming until it is actually over rather than dropping off at lunchtime.
// In Atlanta, not the server's UTC: midnight UTC is 8pm here, which dropped
// an evening event while it was still running.
const startOfToday = () => startOfEasternDay(new Date());

/**
 * The next and the last 20 club events, counted from the check-in rows. Past
 * events, most recent first: leaving the upcoming list used to mean leaving the
 * site, so nothing recorded that an event ran. Attendance stands in for the
 * capacity badge, which means nothing once the room has emptied.
 */
async function loadEvents() {
  try {
    const { upcoming, past } = await lastGood("events", () =>
      publicClient(PublicSiteService).events({
        since: timestampFromDate(startOfToday()),
      }),
    );
    const listed = (event: (typeof upcoming)[number]) => ({
      id: event.id,
      title: event.title,
      description: event.description ?? null,
      location: event.location ?? null,
      eventDate: toDate(event.eventDate ?? 0),
      maxCheckIns: event.maxCheckIns ?? null,
      currentCheckIns: event.currentCheckIns,
    });
    // A held answer can be from before midnight: yesterday's events have passed.
    const since = startOfToday();
    const next = upcoming.map(listed);
    const ended = next.filter((event) => event.eventDate < since).reverse();
    return {
      upcoming: next.filter((event) => event.eventDate >= since),
      past: [...ended, ...past.map(listed)],
    };
  } catch (error) {
    return unreachable(error, "events", { upcoming: [], past: [] });
  }
}

type ListedEvent = Awaited<ReturnType<typeof loadEvents>>["upcoming"][number];

function EventRow({ event, past }: { event: ListedEvent; past?: boolean }) {
  const { month, day, year, weekday } = eventDateParts(event.eventDate);
  const full =
    !past && !!event.maxCheckIns && event.currentCheckIns >= event.maxCheckIns;

  return (
    <li className="grid gap-x-6 gap-y-1.5 border-t border-[#ADE1E5]/15 py-5 lg:grid-cols-[5.5rem_1fr_19rem] lg:items-baseline">
      <p className={TYPE.date}>
        {month} {day}
        {past && (
          <span className="block text-base font-normal text-neutral-400">
            {year}
          </span>
        )}
      </p>
      <div>
        <h3 className={TYPE.row}>{event.title}</h3>
        {full && (
          <span className="mt-2 inline-block rounded-full bg-[#0A2C2D] px-3 py-1 text-sm font-medium text-white">
            Full
          </span>
        )}
        {event.description && (
          <p className="mt-2 max-w-prose text-base leading-relaxed text-neutral-300">
            {event.description}
          </p>
        )}
      </div>
      <p className="text-base text-neutral-400">
        {past
          ? [weekday, event.location].filter(Boolean).join(" · ")
          : eventWhenWhere(event.eventDate, event.location)}
        {past && event.currentCheckIns > 0 && (
          <span className="block">{event.currentCheckIns} checked in</span>
        )}
      </p>
    </li>
  );
}

export default async function EventsPage() {
  // Two independent reads; the slower one is the whole cost.
  const [events, { term, sessions }] = await Promise.all([
    loadEvents(),
    loadBootcampSessions(),
  ]);
  const { upcoming } = events;
  // A kickoff is listed while it is coming up, not once it is over.
  const { past } = splitByDay(
    [...events.past, ...PAST_EVENTS].filter(
      ({ title }) => !/kickoff/i.test(title),
    ),
    startOfToday(),
  );
  const bootcamp = splitByDay(sessions, startOfToday());
  const nextSession = bootcamp.upcoming[0];
  const nextParts = nextSession && eventDateParts(nextSession.eventDate);
  const fall = recordingsFrom(term);
  let bootcampNote = bootcampBreakNote(bootcamp.past.length > 0);
  if (fall) bootcampNote = recordingsNote(fall);
  else if (nextParts)
    bootcampNote = `The next bootcamp session is ${nextParts.month} ${nextParts.day}.`;

  return (
    <PublicPage
      title="Club events"
      lede={
        <>
          Meetings, workshops and talks open to DS@GT members.{" "}
          {fall
            ? "This spring's bootcamp recordings are on the"
            : "The weekly bootcamp sessions are on the"}{" "}
          <Link
            href="/bootcamp"
            className="decoration-dsgt-teal text-white underline underline-offset-4"
          >
            bootcamp page
          </Link>
          , and Hacklytics has its own.
        </>
      }
      photo={{
        src: databricksFall,
        alt: "A full lecture hall at the DS@GT Databricks event, Fall 2025, with a DS@GT slide on the screen",
        className: "object-[50%_25%] nav:object-[50%_100%]",
      }}
    >
      <Block id="upcoming" title="Upcoming">
        {upcoming.length === 0 ? (
          <div className="grid items-start gap-6 lg:grid-cols-[1fr_26rem] lg:gap-14">
            <p className={TYPE.row}>Nothing is scheduled right now.</p>
            <div>
              <p className="mb-5 text-neutral-300">{bootcampNote}</p>
              <div className="flex flex-wrap items-center gap-x-6 gap-y-3">
                <ButtonLink href="/login?callbackUrl=%2Fdashboard">
                  Join DS@GT
                </ButtonLink>
                <TextLink href="/bootcamp">See the bootcamp</TextLink>
              </div>
            </div>
          </div>
        ) : (
          <ul>
            {upcoming.map((event) => (
              <EventRow key={event.id} event={event} />
            ))}
          </ul>
        )}
      </Block>

      {past.length > 0 && (
        <Block id="past" title="Past">
          <ul>
            {past.map((event) => (
              <EventRow key={event.id} event={event} past />
            ))}
          </ul>
        </Block>
      )}
    </PublicPage>
  );
}
