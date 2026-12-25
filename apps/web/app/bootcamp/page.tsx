import type { BootcampSession } from "@/lib/bootcamp-sessions.server";
import type { Metadata } from "next";
import lectureHall from "@/assets/images/photos/hacklytics-2025-lecture-hall.jpg";
import PublicPage from "@/components/PublicPage";
import { Block, ButtonLink, NextStep } from "@/components/PublicPage/parts";
import WeekArt from "@/components/WeekArt";
import { BOOTCAMP_CURRICULUM } from "@/lib/bootcamp-schedule";
import { loadBootcampSessions } from "@/lib/bootcamp-sessions.server";
import { startOfEasternDay } from "@/lib/eastern-time";
import {
  bootcampBreakNote,
  bootcampSummary,
  eventDateParts,
  eventWhenWhere,
  recordingsFrom,
  recordingsSummary,
  sessionTitle,
  splitByDay,
  termLabel,
} from "@/lib/public-events";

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

function SessionRow({ session }: { session: BootcampSession }) {
  const { month, day } = eventDateParts(session.eventDate);
  const week = session.bootcampWeek;

  return (
    <li className="grid grid-cols-[1fr_auto] items-center gap-x-4 gap-y-1.5 border-t border-[#ADE1E5]/15 py-5 lg:grid-cols-[9.5rem_1fr_12.5rem_8.75rem] lg:gap-x-6">
      <p className="text-dsgt-teal text-[32px] leading-none font-bold tracking-[-0.045em] whitespace-nowrap lg:text-[40px]">
        {month} {day}
      </p>
      <h4 className="col-start-1 text-[21px] leading-tight font-semibold tracking-[-0.035em] text-white lg:col-start-2 lg:text-[28px]">
        {sessionTitle(session.title)}
      </h4>
      <p className="col-start-1 text-base text-neutral-400 lg:col-start-3">
        <span className="block">{week ? `Week ${week}` : "Session"}</span>
        {/* No room: enrolled members see it in the portal. */}
        {eventWhenWhere(session.eventDate, null)}
      </p>
      {week !== null && (
        <WeekArt
          week={week}
          className={`col-start-2 row-span-3 row-start-1 h-auto justify-self-end lg:col-start-4 lg:row-span-1 ${week < 7 ? "w-14 lg:w-20" : "w-24 lg:w-[140px]"}`}
        />
      )}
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
  const termOver = upcoming.length === 0 && past.length > 0;

  return (
    <PublicPage
      title="Bootcamp"
      lede={
        fall
          ? "Eight weeks from data wrangling to deep learning. It is taught in person each fall. In spring you get the recordings and notebooks, one week at a time."
          : "Eight weeks of Python and data science, in person, from data wrangling to deep learning. The last two weeks go to a project of your own."
      }
      action={<ButtonLink href="/club/bootcamp">Join in the portal</ButtonLink>}
      photo={{
        src: lectureHall,
        alt: "A presenter at the front of a full lecture hall during a Hacklytics 2025 workshop",
        className: "object-[50%_65%]",
      }}
    >
      {!termOver && (
        <Block>
          <dl className="grid gap-x-10 sm:grid-cols-3">
            {facts.map((fact) => (
              <div key={fact.label} className="border-t border-[#ADE1E5]/15 py-4">
                <dt className="text-sm text-neutral-400">{fact.label}</dt>
                <dd className="mt-1 text-xl font-semibold text-white">
                  {fact.value}
                </dd>
              </div>
            ))}
          </dl>
        </Block>
      )}

      {!fall && (
        <Block
          id="sessions"
          title={term ? `${termLabel(term)} sessions` : "Sessions"}
          aside={termOver ? bootcampBreakNote(true) : undefined}
        >
          {sessions.length === 0 ? (
            <p className="max-w-xl text-lg text-neutral-300">
              Dates{term && ` for ${termLabel(term)}`} have not been posted yet.
              They appear here once the officers schedule them.
            </p>
          ) : (
            <div className="space-y-14">
              {(
                [
                  ["Upcoming", upcoming],
                  ["Past", past],
                ] as const
              ).map(
                ([label, rows]) =>
                  rows.length > 0 && (
                    <div key={label}>
                      {/* One group needs no visible label; the heading stays for screen readers. */}
                      <h3
                        className={
                          upcoming.length > 0 && past.length > 0
                            ? "mb-4 text-2xl font-semibold text-white"
                            : "sr-only"
                        }
                      >
                        {label}
                      </h3>
                      <ul>
                        {rows.map((session) => (
                          <SessionRow key={session.id} session={session} />
                        ))}
                      </ul>
                    </div>
                  ),
              )}
            </div>
          )}
        </Block>
      )}

      {(fall || sessions.length === 0) && BOOTCAMP_CURRICULUM.length > 0 && (
        <Block id="syllabus" title="Syllabus">
          <ol className="grid grid-cols-2 gap-x-4 gap-y-12 md:grid-cols-4">
            {BOOTCAMP_CURRICULUM.map((item) => (
              <li key={item.week}>
                <div className="mb-6 flex h-24 items-end">
                  <WeekArt
                    week={item.week}
                    className={`h-auto ${item.week < 7 ? "w-20" : "w-[140px]"}`}
                  />
                </div>
                <p className="text-dsgt-teal text-[42px] leading-none font-bold tracking-[-0.04em]">
                  {item.week}
                </p>
                <p className="mt-3 leading-snug font-medium text-white">
                  {item.title}
                </p>
              </li>
            ))}
          </ol>
        </Block>
      )}

      <NextStep
        title={
          <>
            Join the
            <br />
            bootcamp.
          </>
        }
      >
        <p>
          The bootcamp is a free, optional add-on to a DS@GT membership, which
          is free too. It covers one semester. Sign in to the portal to join the
          club and add it.
        </p>
        <ButtonLink href="/club/bootcamp">Join in the portal</ButtonLink>
      </NextStep>
    </PublicPage>
  );
}
