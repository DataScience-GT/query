import type { Metadata } from "next";
import hacklyticsTeam from "@/assets/images/photos/hacklytics-2026-team.jpg";
import PublicPage from "@/components/PublicPage";
import { Block, ButtonLink, NextStep } from "@/components/PublicPage/parts";

export const metadata: Metadata = {
  title: "Team",
  description:
    "The students who run DS: the bootcamp, club projects, events and Hacklytics.",
  alternates: { canonical: "/team" },
  openGraph: {
    title: "Team | DS@GT",
    description:
      "The students who run DS: the bootcamp, club projects, events and Hacklytics.",
  },
};

// The deadline bar has to drop off after the deadline without a redeploy.
export const revalidate = 300;

type Person = { name: string; title: string; bio: string; href?: string };

const OFFICERS: Person[] = [
  {
    name: "Aamogh Sawant",
    title: "President",
    href: "https://aamogh.vercel.app/",
    bio: "Aamogh oversees DS@GT operations, leading the executive board and coordinating with faculty and industry partners to shape data science at Georgia Tech.",
  },
  {
    name: "Diya Kaimal",
    title: "Vice President & Co-Director of Hacklytics",
    bio: "Diya serves as Vice President and Co-Director of Hacklytics, DS@GT's flagship datathon, managing event organization, corporate sponsorships, and member-facing programming.",
  },
];

const BOARD: Person[] = [
  {
    name: "Nitya Patil",
    title: "Director of Marketing",
    bio: "Nitya directs social media, graphic design, and outreach strategies to increase engagement with DS@GT both on and off campus.",
  },
  {
    name: "Aishi Agarwal",
    title: "Co-Director of External Affairs",
    bio: "Aishi develops strategic partnerships and manages sponsor communications to support club initiatives and industry collaboration.",
  },
  {
    name: "Vishal Luthra",
    title: "Co-Director of External Affairs",
    bio: "Vishal manages sponsor communications and builds industry partnerships that support DS@GT initiatives.",
  },
  {
    name: "Minjee Yi",
    title: "Co-Director of Logistics",
    bio: "Minjee coordinates logistics for club events and Hacklytics, managing smooth operations and collaborating with external sponsors.",
  },
  {
    name: "Francisco Valentinotti",
    title: "Co-Director of Logistics",
    bio: "Francisco manages event logistics so club programs and Hacklytics run on schedule.",
  },
  {
    name: "Yashika Reddy",
    title: "Director of Events",
    bio: "Yashika manages room bookings, catering, and volunteer coordination, ensuring technical workshops and socials execute perfectly.",
  },
  {
    name: "Sahith Rajesh",
    title: "Co-Director of Content",
    bio: "Sahith leads the Content team in managing Bootcamp and Udemy courses, helping members build professional ML projects.",
  },
  {
    name: "Victor Gong",
    title: "Co-Director of Content",
    bio: "Victor oversees Bootcamp workshops, ensuring members learn core data science skills and complete polished, industry-ready projects.",
  },
];

const FACULTY: Person[] = [
  {
    name: "Jacob Abernathy",
    title: "Club Advisor",
    bio: "Jacob is an Assistant Professor in the School of Computer Science and serves as a faculty advisor to DS@GT. His research focuses on machine learning, optimization, and data-driven decision-making, with applications spanning economics and large-scale systems.",
  },
  {
    name: "IDEaS @ Georgia Tech",
    title: "Supervising Lab",
    bio: "The Institute for Data Engineering and Science (IDEaS) is the Georgia Tech lab that oversees DS@GT. It connects government, industry, and academia to advance foundational data science research and provides the faculty expertise that powers our club.",
  },
];

/** Two large entries side by side, as the officers and the faculty are set. */
function Profiles({
  people,
  nameSize,
}: {
  people: Person[];
  nameSize: string;
}) {
  return (
    <div className="grid gap-10 md:grid-cols-2 md:gap-16">
      {people.map(({ name, title, bio, href }) => (
        <div key={name}>
          <h3
            className={`leading-none font-bold tracking-[-0.03em] [font-kerning:none] text-balance text-white ${nameSize}`}
          >
            {href ? (
              <a
                href={href}
                target="_blank"
                rel="noopener noreferrer"
                className="inline-flex min-h-11 items-center transition-colors hover:text-[#79C7C5]"
              >
                {name}
              </a>
            ) : (
              name
            )}
          </h3>
          <p className="mt-3 text-lg font-medium text-[#79C7C5]">{title}</p>
          <p className="mt-3 text-lg leading-normal text-neutral-300">{bio}</p>
        </div>
      ))}
    </div>
  );
}

const Team = () => (
  <PublicPage
    title="Meet the team"
    lede="The students who run DS@GT: the bootcamp, club projects, events, and Hacklytics."
    photo={{
      src: hacklyticsTeam,
      alt: "DS@GT executive board at Hacklytics 2026",
      // Sized by width, never the shared fixed heights: eleven people fill the
      // frame edge to edge, and a shorter band would put heads under the wave.
      className: "h-[54.7vw]! object-[50%_40%] max-nav:mt-7",
    }}
  >
    <Block id="board" title="Executive board 2026–2027">
      <Profiles
        people={OFFICERS}
        nameSize="text-[clamp(2.25rem,4vw,3.25rem)]"
      />
      <ul className="mt-14">
        {BOARD.map(({ name, title, bio }) => (
          <li
            key={name}
            className="grid gap-x-6 gap-y-1 border-t border-[#ADE1E5]/15 py-6 md:grid-cols-[300fr_320fr_516fr] md:items-baseline"
          >
            <h3 className="text-[24px] leading-tight font-semibold tracking-tight text-white">
              {name}
            </h3>
            <p className="font-medium text-[#79C7C5]">{title}</p>
            <p className="leading-normal text-neutral-300">{bio}</p>
          </li>
        ))}
      </ul>
    </Block>

    <Block id="faculty" title="Faculty">
      <Profiles
        people={FACULTY}
        nameSize="text-[clamp(1.75rem,2.8vw,2.25rem)]"
      />
    </Block>

    <NextStep title="Lead a team.">
      <p>
        Join the executive board and help run the bootcamp, projects, events or
        Hacklytics.
      </p>
      <ButtonLink href="/login?callbackUrl=%2Fdashboard">Join DS@GT</ButtonLink>
    </NextStep>
  </PublicPage>
);

export default Team;
