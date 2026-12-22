import type { Metadata } from "next";
import Link from "next/link";
import databricksFall from "@/assets/images/photos/databricks-fall-2025.jpg";
import Photo from "@/components/Photo";
import PublicPage from "@/components/PublicPage";
import { loadBootcampSessions } from "@/lib/bootcamp-sessions.server";
import {
  bootcampBreakNote,
  eventDateParts,
  eventWhenWhere,
  recordingsFrom,
  recordingsNote,
  splitByDay,
} from "@/lib/public-events";
import { publicClient, unreachable } from "@/lib/rpc/public";
import { toDate } from "@/lib/rpc/time";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";

import { startOfEasternDay } from "@/lib/eastern-time";
import { PublicSiteService } from "@query/contract/gen/query/v1/public_site_pb";

export const metadata: Metadata = {
  title: "Events",
  description:
    "Upcoming DS meetings, workshops and talks at Georgia Tech, open to members.",
  alternates: { canonical: "/events" },
  openGraph: {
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
 * signed in, so it carries no caller and stays prerendered.
 */
// Bootcamp sessions share this table and are listed on /bootcamp, which is why
// every query below filters on bootcamp_term being null.
// Every five minutes, not every request, matching /projects. force-dynamic
// bought freshness nobody saw — proxy.ts already serves this max-age=3600.
export const revalidate = 300;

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
    const { upcoming, past } = await publicClient(PublicSiteService).events({
      since: timestampFromDate(startOfToday()),
    });
    const listed = (event: (typeof upcoming)[number]) => ({
      id: event.id,
      title: event.title,
      description: event.description ?? null,
      location: event.location ?? null,
      eventDate: toDate(event.eventDate ?? 0),
      maxCheckIns: event.maxCheckIns ?? null,
      currentCheckIns: event.currentCheckIns,
    });
    return { upcoming: upcoming.map(listed), past: past.map(listed) };
  } catch (error) {
    return unreachable(error, "events", { upcoming: [], past: [] });
  }
}

type ListedEvent = Awaited<ReturnType<typeof loadEvents>>["upcoming"][number];

function EventRow({ event, past }: { event: ListedEvent; past?: boolean }) {
  const { month, day } = eventDateParts(event.eventDate);
  const full =
    !past && !!event.maxCheckIns && event.currentCheckIns >= event.maxCheckIns;

  return (
    <li className="grid grid-cols-[3.5rem_1fr] gap-x-5 py-6 first:pt-0 last:pb-0 sm:grid-cols-[4.5rem_1fr] sm:gap-x-8">
      <div className={past ? "text-[#7a7a7a]" : "text-dsgt-teal"}>
        <p className="font-mono text-xs tracking-[0.2em] uppercase">{month}</p>
        <p className="text-3xl leading-none font-bold tabular-nums sm:text-4xl">
          {day}
        </p>
      </div>
      <div>
        <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
          <h3
            className={`text-lg font-semibold ${past ? "text-neutral-300" : "text-white"}`}
          >
            {event.title}
          </h3>
          {full && (
            <span className="border border-amber-500/30 bg-amber-500/10 px-2 py-0.5 font-mono text-[11px] tracking-widest text-amber-300 uppercase">
              Full
            </span>
          )}
          {past && event.currentCheckIns > 0 && (
            <span className="font-mono text-[11px] text-neutral-400">
              {event.currentCheckIns} checked in
            </span>
          )}
        </div>
        <p className="mt-1 text-sm text-neutral-400">
          {eventWhenWhere(event.eventDate, event.location)}
        </p>
        {event.description && (
          <p className="mt-2 max-w-prose text-sm leading-relaxed text-neutral-400">
            {event.description}
          </p>
        )}
      </div>
    </li>
  );
}

export default async function EventsPage() {
  // Two independent reads; the slower one is the whole cost.
  const [{ upcoming, past }, { term, sessions }] = await Promise.all([
    loadEvents(),
    loadBootcampSessions(),
  ]);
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
            className="text-dsgt-teal underline underline-offset-4"
          >
            bootcamp page
          </Link>
          , and Hacklytics has its own.
        </>
      }
    >
      <Photo
        src={databricksFall}
        alt="A full lecture hall at the DS@GT Databricks event, Fall 2025, with a DS@GT slide on the screen"
        className="mb-16 h-auto w-full max-w-4xl rounded-lg md:mb-20"
        sizes="(min-width: 1024px) 896px, 100vw"
        placeholder="blur"
      />
      <div className="max-w-4xl text-white">
        <section aria-labelledby="upcoming">
          <h2
            id="upcoming"
            className="mb-8 border-b border-white/10 pb-3 font-mono text-xs tracking-[0.3em] text-neutral-300 uppercase"
          >
            Upcoming
          </h2>
          {upcoming.length === 0 ? (
            <p className="max-w-xl text-neutral-300">
              Nothing is scheduled right now. {bootcampNote}
            </p>
          ) : (
            <ul className="divide-y divide-white/5">
              {upcoming.map((event) => (
                <EventRow key={event.id} event={event} />
              ))}
            </ul>
          )}
        </section>

        {past.length > 0 && (
          <section className="mt-24" aria-labelledby="past">
            <h2
              id="past"
              className="mb-8 border-b border-white/10 pb-3 font-mono text-xs tracking-[0.3em] text-neutral-400 uppercase"
            >
              Past
            </h2>
            <ul className="divide-y divide-white/5">
              {past.map((event) => (
                <EventRow key={event.id} event={event} past />
              ))}
            </ul>
          </section>
        )}
      </div>
    </PublicPage>
  );
}
