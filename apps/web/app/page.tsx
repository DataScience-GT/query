import type { Metadata } from "next";
import heroCrowd from "@/assets/images/photos/hacklytics-2026-crowd.jpg";
import signPhoto from "@/assets/images/photos/hacklytics-2024-sign.jpg";
import hallPhoto from "@/assets/images/photos/hacklytics-2025-hall.jpg";
import atriumPhoto from "@/assets/images/photos/hacklytics-2026-atrium.jpg";
import teamPhoto from "@/assets/images/photos/hacklytics-2026-team.jpg";
import DeadlineBar, { applicationsOpen } from "@/components/DeadlineBar";
import Footer from "@/components/Footer";
import HeroWaves from "@/components/HeroWaves";
import HomeBootcamp from "@/components/HomeBootcamp";
import Navbar from "@/components/Navbar";
import Photo from "@/components/Photo";
import ProjectTable from "@/components/ProjectTable";
import { ButtonLink, TextLink } from "@/components/PublicPage/parts";
import { loadBootcampSessions } from "@/lib/bootcamp-sessions.server";
import { groupClubProjects } from "@/lib/club-projects";
import { loadClubProjects } from "@/lib/club-projects.server";
import { recordingsFrom, splitByDay, termLabel } from "@/lib/public-events";

import { startOfEasternDay } from "@/lib/eastern-time";
import { HACKLYTICS_URL } from "@query/core";

export const metadata: Metadata = {
  description:
    "DS@GT is the largest student-run data science organization at Georgia Tech: a weekly bootcamp, club projects, and Hacklytics, our annual datathon.",
  alternates: { canonical: "/" },
  openGraph: {
    title: "DS@GT | Data Science at Georgia Tech",
    description:
      "The largest student-run data science organization at Georgia Tech: a weekly bootcamp, club projects, and Hacklytics.",
  },
};

export const revalidate = 300;

const HACKLYTICS_FACTS = [
  ["When", "February 26–28, 2027"],
  ["Where", "Klaus Advanced Computing Building"],
  ["Teams", "Up to 4 people"],
  ["Room for", "1,000+ hackers"],
  ["Cost", "Free, in person"],
] as const;

const FAN_PHOTO =
  "absolute rounded-[18px] object-cover outline-[6px] outline-[#050505] outline-solid transition-transform duration-300 hover:-translate-y-2.5 hover:rotate-0";

export default async function HomePage() {
  const [club, { term, sessions }] = await Promise.all([
    loadClubProjects(),
    loadBootcampSessions(),
  ]);
  const { upcoming, past } = splitByDay(
    sessions,
    startOfEasternDay(new Date()),
  );
  const { current: currentProjects } = groupClubProjects(club.projects);
  const open = applicationsOpen();

  return (
    <div
      id="home-page"
      className="selection:bg-dsgt-teal/30 relative overflow-x-clip bg-[#050505] font-sans text-neutral-300"
    >
      <DeadlineBar />
      <Navbar />

      <main>
        {/* HERO */}
        <section className="relative isolate -mt-[68px] min-h-[900px] overflow-hidden pt-[104px] pb-[290px] nav:-mt-[92px] nav:min-h-[1130px] nav:pt-[138px]">
          <div className="absolute inset-x-0 bottom-0 h-[190px] nav:h-[300px]">
            <Photo
              src={heroCrowd}
              alt="A packed lecture hall at Hacklytics 2026"
              fill
              sizes="100vw"
              className="object-cover object-[50%_55%]"
              loading="eager"
              fetchPriority="high"
              placeholder="blur"
            />
            <div className="absolute inset-0 bg-[#003c3d]/30" />
          </div>
          <div className="relative z-10 mx-auto max-w-7xl px-5 sm:px-8 nav:px-12">
            <h1 className="text-[clamp(4rem,23.3vw,5.7rem)] leading-[0.84] font-black tracking-[-0.04em] text-white sm:text-[15vw] nav:text-[clamp(8rem,13.9vw,11.125rem)]">
              Data <br className="sm:hidden" />
              Science
              <br />@ GT
            </h1>
            <p className="mt-6 max-w-[440px] text-[17px] leading-normal nav:mt-11 nav:text-[19px]">
              The largest student-run data science organization at Georgia Tech.
              We bridge the gap between classroom theory and production
              engineering.
            </p>
            <div className="mt-5 flex flex-col items-start gap-3 sm:flex-row sm:items-center sm:gap-7 nav:mt-8">
              <ButtonLink href="/login?callbackUrl=%2Fdashboard">
                Join DS@GT
              </ButtonLink>
              <TextLink href={HACKLYTICS_URL}>
                {open ? "Register for Hacklytics" : "About Hacklytics"}
              </TextLink>
            </div>
          </div>
          <HeroWaves />
        </section>

        <HomeBootcamp
          nextSession={upcoming[0] ?? null}
          termOver={past.length > 0}
          recordings={recordingsFrom(term)}
        />

        {/* PROJECTS */}
        <section
          aria-labelledby="projects-heading"
          className="mx-auto grid max-w-7xl grid-cols-1 gap-x-14 px-5 pt-[88px] sm:px-8 nav:grid-cols-[minmax(0,1fr)_auto] nav:px-12 nav:pt-[168px]"
        >
          <h2
            id="projects-heading"
            className="text-[clamp(3.125rem,5.9vw,4.75rem)] leading-[0.96] font-bold tracking-[-0.03em] text-white"
          >
            Build it in <br className="max-sm:hidden" />a club project.
          </h2>
          <div className="order-last mt-4 nav:order-none nav:mt-0 nav:self-end">
            <TextLink href="/projects">All club projects</TextLink>
          </div>
          <div className="min-w-0 nav:col-span-2">
            {!club.open && (
              <p className="mt-8">
                Applications reopen when {termLabel(club.term)} projects open.
              </p>
            )}
            {currentProjects.length > 0 ? (
              <ProjectTable projects={currentProjects} open={club.open} />
            ) : (
              club.open && (
                <p className="mt-8">
                  The project roster is being updated —{" "}
                  <TextLink href="/projects">see all club projects</TextLink>.
                </p>
              )
            )}
          </div>
        </section>

        {/* HACKLYTICS */}
        <section
          aria-labelledby="hacklytics-heading"
          className="mx-auto max-w-7xl px-5 pt-[88px] sm:px-8 nav:px-12 nav:pt-40"
        >
          {/* No kerning: it runs y into t. The wider line needs a smaller size from nav: up. */}
          <h2
            id="hacklytics-heading"
            className="text-[clamp(3.25rem,16.4vw,4rem)] leading-[0.96] font-bold tracking-[-0.03em] text-white [font-kerning:none] nav:-ml-1.5 nav:text-[clamp(5.875rem,9.5vw,7.75rem)] nav:whitespace-nowrap"
          >
            Ship it at Hacklytics.
          </h2>

          <div className="mt-8 grid nav:mt-14 nav:grid-cols-[minmax(0,30rem)_minmax(0,1fr)] nav:grid-rows-[auto_1fr_auto] nav:gap-x-10">
            {/* First in the DOM so it leads on phones. */}
            <div className="relative mx-auto aspect-[664/440] w-full max-w-[664px] max-nav:mb-6 nav:col-start-2 nav:row-span-2 nav:row-start-1">
              <Photo
                src={hallPhoto}
                alt="Hackers in a full lecture hall at Hacklytics 2025"
                className={`${FAN_PHOTO} top-[calc(30%+24px)] left-0 h-[60%] w-[60%] -rotate-8 nav:top-[calc(19%+30px)] nav:left-[3%] nav:h-[64%]`}
                sizes="(min-width: 1000px) 400px, 60vw"
              />
              <Photo
                src={signPhoto}
                alt="The Hacklytics 2024 balloon sign over a crowd"
                className={`${FAN_PHOTO} top-[calc(34%+24px)] right-0 h-[60%] w-[60%] rotate-8 nav:top-[calc(22%+30px)] nav:right-[2%] nav:h-[64%]`}
                sizes="(min-width: 1000px) 400px, 60vw"
              />
              <Photo
                src={atriumPhoto}
                alt="A packed atrium at Hacklytics 2026"
                className={`${FAN_PHOTO} top-[2%] left-[13%] h-[72%] w-[74%] nav:top-[calc(2%-30px)] nav:left-[22%] nav:h-[70%] nav:w-[63%]`}
                sizes="(min-width: 1000px) 420px, 74vw"
              />
            </div>

            <p className="mt-8 nav:col-start-1 nav:row-start-1 nav:mt-0 nav:text-[19px]">
              Georgia Tech&apos;s 36-hour data science and AI hackathon.
            </p>

            {/* Above the facts on phones, under both columns from nav: up. */}
            <div className="mt-6 nav:col-span-2 nav:row-start-3 nav:mt-12">
              {open ? (
                <div className="flex flex-col gap-4 rounded-[22px] bg-[#0A2C2D] p-[22px] text-lg leading-snug font-medium text-white sm:flex-row sm:items-center sm:justify-between sm:rounded-full sm:py-3.5 sm:pr-3.5 sm:pl-[30px] nav:text-[19px]">
                  <p>Applications close January 20 at 11:59 PM EST</p>
                  <ButtonLink href={HACKLYTICS_URL}>Register</ButtonLink>
                </div>
              ) : (
                <TextLink href={HACKLYTICS_URL}>About Hacklytics</TextLink>
              )}
            </div>

            <dl className="mt-7 nav:col-start-1 nav:row-start-2">
              {HACKLYTICS_FACTS.map(([label, value]) => (
                <div
                  key={label}
                  className="grid grid-cols-[92px_1fr] border-t border-[#ADE1E5]/15 py-3 sm:grid-cols-[120px_1fr]"
                >
                  <dt className="text-neutral-400">{label}</dt>
                  <dd className="text-white">{value}</dd>
                </div>
              ))}
            </dl>
          </div>

          <p className="mt-7 text-[14px] text-neutral-400 nav:mt-8 nav:text-[15px]">
            <span className="font-medium text-neutral-300">2026:</span> more
            than 1,200 sign-ups from over 200 universities.{" "}
            <span className="font-medium text-neutral-300">
              Sponsors included
            </span>{" "}
            Intuit, Databricks, Sphinx AI, Growth Factor, Scale, Figma, D. E.
            Shaw, AT&amp;T and Actian.
          </p>
        </section>

        {/* JOIN */}
        <section
          aria-labelledby="join-heading"
          className="relative mt-[72px] nav:mt-[88px]"
        >
          <div className="relative h-[72vw] nav:h-[max(700px,42vw)]">
            <Photo
              src={teamPhoto}
              alt="DS@GT executive board at Hacklytics 2026"
              fill
              sizes="100vw"
              className="object-cover object-[50%_62%]"
              placeholder="blur"
            />
            <svg
              aria-hidden="true"
              viewBox="0 0 1280 700"
              preserveAspectRatio="none"
              className="absolute inset-0 h-full w-full"
            >
              <path
                d="M0 -2H1280V40C1080 -10 860 90 620 56S200 10 0 74Z"
                fill="#050505"
              />
              <path
                d="M0 462C190 392 360 512 610 462S1010 322 1280 412V702H0Z"
                fill="#00A8A8"
              />
              <path
                d="M0 494C190 430 360 536 610 496S1010 362 1280 462V702H0Z"
                fill="#050505"
              />
            </svg>
          </div>
          <div className="relative mx-auto max-w-7xl px-5 sm:px-8 nav:absolute nav:inset-x-0 nav:bottom-8 nav:flex nav:items-end nav:justify-between nav:gap-10 nav:px-12">
            <h2
              id="join-heading"
              className="text-[clamp(4.75rem,9.5vw,8.25rem)] leading-[0.86] font-black tracking-[-0.04em] text-white"
            >
              Join <br className="sm:hidden" />
              DS@GT.
            </h2>
            <div className="nav:w-[min(22.5rem,30vw)]">
              <p className="mt-4 mb-5 leading-[1.45] font-medium nav:mt-0 nav:text-lg">
                Make an account to get weekly updates, sign up for the bootcamp,
                and find a club project.
              </p>
              <ButtonLink href="/login?callbackUrl=%2Fdashboard">
                Join DS@GT
              </ButtonLink>
            </div>
          </div>
        </section>
      </main>

      <Footer wave={false} />
    </div>
  );
}
