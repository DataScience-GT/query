import type { BootcampSession } from "@/lib/bootcamp-sessions.server";
import { TextLink } from "@/components/PublicPage/parts";
import WeekArt from "@/components/WeekArt";
import { BOOTCAMP_CURRICULUM } from "@/lib/bootcamp-schedule";
import {
  bootcampBreakNote,
  eventDateParts,
  recordingsNote,
  sessionTitle,
} from "@/lib/public-events";

const BOOTCAMP_ARC = BOOTCAMP_CURRICULUM.reduce<
  { first: number; last: number; title: string }[]
>((arc, { week, title }) => {
  const prev = arc.at(-1);
  if (prev?.title === title) prev.last = week;
  else arc.push({ first: week, last: week, title });
  return arc;
}, []);

function NextSession({ session }: { session: BootcampSession }) {
  const { weekday, month, day, time } = eventDateParts(session.eventDate);
  const title = sessionTitle(session.title);

  return (
    <p>
      Next bootcamp session:{" "}
      <span className="font-medium text-white">
        {session.bootcampWeek
          ? `Week ${session.bootcampWeek}: ${title}`
          : title}
      </span>
      {" · "}
      {weekday.slice(0, 3)}, {month} {day} · {time}
    </p>
  );
}

/** The home page's bootcamp section: the eight weeks and where they stand. */
export default function HomeBootcamp({
  nextSession,
  termOver,
  recordings,
}: {
  nextSession: BootcampSession | null;
  termOver: boolean;
  /** In spring, the fall whose recordings are the bootcamp. */
  recordings?: string;
}) {
  return (
    <section
      id="about"
      aria-labelledby="bootcamp-heading"
      className="nav:px-12 nav:pt-32 mx-auto max-w-7xl scroll-mt-24 px-5 pt-[88px] sm:px-8"
    >
      <div className="nav:flex-row nav:items-end nav:justify-between nav:gap-20 flex flex-col gap-4">
        <h2
          id="bootcamp-heading"
          className="text-[clamp(3.125rem,5.9vw,4.75rem)] leading-[0.96] font-bold tracking-[-0.03em] text-white"
        >
          Learn it in <br className="max-sm:hidden" />
          the bootcamp.
        </h2>
        <p className="nav:text-[17px] max-w-[430px] leading-[1.55]">
          {recordings
            ? "Taught in person each fall. In spring the recordings and notebooks open one week at a time, from data wrangling to deep learning."
            : "One session a week, from data wrangling to deep learning. The last weeks are yours to spend on a project of your own. Free and in person."}
        </p>
      </div>

      <ol className="group/arc nav:mt-16 nav:grid-cols-8 nav:gap-0 mt-10 grid grid-cols-2 gap-x-6 gap-y-9 sm:grid-cols-4">
        {BOOTCAMP_ARC.map(({ first, last, title }) => {
          const project = last > first;
          return (
            <li
              key={first}
              className={`nav:row-span-3 nav:grid nav:grid-rows-subgrid nav:gap-y-0 nav:pr-3.5 transition-opacity group-hover/arc:opacity-45 hover:opacity-100! ${project ? "col-span-2" : ""}`}
            >
              <WeekArt
                week={first}
                className={`nav:mb-[26px] mb-4 h-auto w-full ${project ? "max-w-[276px]" : "max-w-[116px]"}`}
              />
              <p className="text-dsgt-teal nav:text-[42px] text-[34px] leading-none font-bold tracking-[-0.04em]">
                <span className="sr-only">Week </span>
                {project ? `${first}–${last}` : first}
              </p>
              <p className="nav:mt-3 mt-2 leading-[1.3] font-medium text-white">
                {title}
              </p>
            </li>
          );
        })}
      </ol>

      <div className="nav:mt-11 nav:flex-row nav:items-center nav:justify-between mt-8 flex flex-col items-start gap-3 text-neutral-400">
        {recordings ? (
          <p>{recordingsNote(recordings)}</p>
        ) : nextSession ? (
          <NextSession session={nextSession} />
        ) : (
          <p>{bootcampBreakNote(termOver)}</p>
        )}
        <TextLink href="/bootcamp" className="shrink-0">
          {recordings ? "See the syllabus" : "See the bootcamp"}
        </TextLink>
      </div>
    </section>
  );
}
