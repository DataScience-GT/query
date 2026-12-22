import type { BootcampSession } from "@/lib/bootcamp-sessions.server";
import type { Metadata } from "next";
import Link from "next/link";
import lectureHall from "@/assets/images/photos/hacklytics-2025-lecture-hall.jpg";
import Photo from "@/components/Photo";
import PublicPage from "@/components/PublicPage";
import { BOOTCAMP_CURRICULUM } from "@/lib/bootcamp-schedule";
import { loadBootcampSessions } from "@/lib/bootcamp-sessions.server";
import {
  bootcampSummary,
  eventDateParts,
  eventWhenWhere,
  recordingsFrom,
  recordingsSummary,
  sessionTitle,
  splitByDay,
  termLabel,
} from "@/lib/public-events";

import { startOfEasternDay } from "@/lib/eastern-time";

export const metadata: Metadata = {
  title: "Bootcamp",
  description:
    "The DS bootcamp: weekly Python and data science sessions at Georgia Tech, with the schedule and how to join.",
  alternates: { canonical: "/bootcamp" },
  openGraph: {
    title: "Bootcamp | DS@GT",
    description:
      "The DS bootcamp: weekly Python and data science sessions at Georgia Tech, with the schedule and how to join.",
  },
};

/**
 * The current term's bootcamp: where and when it meets, the sessions the
 * officers have scheduled, and how to join. Nothing meets in spring, so that
 * page says the fall is being replayed and shows the syllabus.
 *
 * Read on the server like /events, since this page's audience is people who
 * are not signed in and the tRPC provider only exists inside the portal.
 */
export const revalidate = 300;

function SessionRow({
  session,
  past,
}: {
  session: BootcampSession;
  past?: boolean;
}) {
  const { month, day } = eventDateParts(session.eventDate);

  return (
    <li className="grid grid-cols-[3.5rem_1fr] gap-x-5 py-5 first:pt-0 last:pb-0 sm:grid-cols-[4.5rem_1fr] sm:gap-x-8">
      <div className={past ? "text-[#7a7a7a]" : "text-dsgt-teal"}>
        <p className="font-mono text-xs tracking-[0.2em] uppercase">{month}</p>
        <p className="text-3xl leading-none font-bold tabular-nums">{day}</p>
      </div>
      <div>
        <p className="font-mono text-[11px] tracking-[0.2em] text-neutral-400 uppercase">
          {session.bootcampWeek ? `Week ${session.bootcampWeek}` : "Session"}
        </p>
        <h3
          className={`mt-1 text-lg font-semibold ${past ? "text-neutral-300" : "text-white"}`}
        >
          {sessionTitle(session.title)}
        </h3>
        <p className="mt-1 text-sm text-neutral-400">
          {/* No room: enrolled members see it in the portal. */}
          {eventWhenWhere(session.eventDate, null)}
        </p>
      </div>
    </li>
  );
}

export default async function BootcampPage() {
  const { term, sessions } = await loadBootcampSessions();
  const { upcoming, past } = splitByDay(
    sessions,
    startOfEasternDay(new Date()),
  );
  const fall = recordingsFrom(term);
  const facts = fall
    ? recordingsSummary(fall)
    : bootcampSummary({ upcoming, past });

  return (
    <PublicPage
      eyebrow={term && termLabel(term)}
      title="Python data science bootcamp"
      lede={
        fall
          ? "Eight weeks from data wrangling to deep learning. It is taught in person each fall. In spring you get the recordings and notebooks, one week at a time."
          : "Eight weeks, in person, from data wrangling to deep learning. The last two weeks go to a project of your own."
      }
    >
      <Photo
        src={lectureHall}
        alt="A presenter at the front of a full lecture hall during a Hacklytics 2025 workshop"
        className="mb-16 h-64 w-full rounded-lg object-cover object-[50%_65%] sm:h-80 md:mb-20 lg:h-[28rem]"
        sizes="(min-width: 1280px) 1184px, 100vw"
        placeholder="blur"
      />
      <div className="max-w-4xl text-white">
        <dl className="grid grid-cols-1 gap-x-10 gap-y-6 border-y border-white/10 py-8 sm:grid-cols-3">
          {facts.map((fact) => (
            <div key={fact.label}>
              <dt className="font-mono text-[11px] tracking-[0.2em] text-neutral-400 uppercase">
                {fact.label}
              </dt>
              <dd className="mt-2 text-xl font-semibold text-white">
                {fact.value}
              </dd>
            </div>
          ))}
        </dl>

        {!fall && (
          <section className="mt-24" aria-labelledby="sessions">
            <h2 id="sessions" className="text-3xl font-bold tracking-tight">
              Sessions
            </h2>
            {sessions.length === 0 ? (
              <p className="mt-6 max-w-xl text-neutral-300">
                Dates{term && ` for ${termLabel(term)}`} have not been posted
                yet. They appear here once the officers schedule them.
              </p>
            ) : (
              <div className="mt-8 space-y-14">
                {upcoming.length > 0 && (
                  <div>
                    <h3 className="mb-6 font-mono text-xs tracking-[0.3em] text-neutral-300 uppercase">
                      Upcoming
                    </h3>
                    <ul className="divide-y divide-white/5">
                      {upcoming.map((session) => (
                        <SessionRow key={session.id} session={session} />
                      ))}
                    </ul>
                  </div>
                )}
                {past.length > 0 && (
                  <div>
                    <h3 className="mb-6 font-mono text-xs tracking-[0.3em] text-neutral-400 uppercase">
                      Past
                    </h3>
                    <ul className="divide-y divide-white/5">
                      {past.map((session) => (
                        <SessionRow key={session.id} session={session} past />
                      ))}
                    </ul>
                  </div>
                )}
              </div>
            )}
          </section>
        )}

        {(fall || sessions.length === 0) && BOOTCAMP_CURRICULUM.length > 0 && (
          <section className="mt-24" aria-labelledby="syllabus">
            <h2 id="syllabus" className="text-3xl font-bold tracking-tight">
              Syllabus
            </h2>
            <ol className="mt-8 grid gap-x-12 sm:grid-cols-2">
              {BOOTCAMP_CURRICULUM.map((item) => (
                <li
                  key={item.week}
                  className="flex items-baseline gap-4 border-b border-white/5 py-3"
                >
                  <span className="text-dsgt-teal w-6 shrink-0 font-mono text-sm tabular-nums">
                    {item.week}
                  </span>
                  <span className="text-neutral-200">{item.title}</span>
                </li>
              ))}
            </ol>
          </section>
        )}

        <section
          className="mt-24 border-t border-white/10 pt-12"
          aria-labelledby="join"
        >
          <h2 id="join" className="text-3xl font-bold tracking-tight">
            Join the bootcamp
          </h2>
          <p className="mt-4 max-w-xl leading-relaxed text-neutral-300">
            The bootcamp is a free, optional add-on to a DS@GT membership, which
            is free too. It covers one semester. Sign in to the portal to join
            the club and add it.
          </p>
          <Link
            href="/club/bootcamp"
            className="bg-dsgt-teal mt-8 inline-flex h-12 items-center justify-center rounded-sm px-6 text-[15px] font-medium text-black transition-colors hover:bg-white"
          >
            Join in the portal
          </Link>
        </section>
      </div>
    </PublicPage>
  );
}
