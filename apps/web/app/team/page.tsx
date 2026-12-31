import type { Metadata } from "next";
import hacklyticsTeam from "@/assets/images/photos/hacklytics-2026-team.jpg";
import PublicPage from "@/components/PublicPage";
import { Block, ButtonLink, NextStep, TYPE } from "@/components/PublicPage/parts";
import { pageMetadata } from "@/lib/share";

export const metadata: Metadata = pageMetadata(
  "Team",
  "The students who run DS: the bootcamp, club projects, events and Hacklytics.",
  "/team",
);

// The deadline bar has to drop off after the deadline without a redeploy.
export const revalidate = 300;

type Person = { name: string; title: string; bio: string; href?: string };

const OFFICERS: Person[] = [
  {
    name: "Aamogh Sawant",
    title: "President",
    href: "https://aamogh.vercel.app/",
    bio: "Leads the executive board and works with faculty and industry partners.",
  },
  {
    name: "Diya Kaimal",
    title: "Vice President & Co-Director of Hacklytics",
    bio: "Runs Hacklytics, sponsorships and member programs.",
  },
];

const BOARD: Person[] = [
  {
    name: "Nitya Patil",
    title: "Director of Marketing",
    bio: "Runs social media, graphic design and outreach.",
  },
  {
    name: "Aishi Agarwal",
    title: "Co-Director of External Affairs",
    bio: "Works with sponsors and industry partners.",
  },
  {
    name: "Vishal Luthra",
    title: "Co-Director of External Affairs",
    bio: "Works with sponsors and industry partners.",
  },
  {
    name: "Minjee Yi",
    title: "Co-Director of Logistics",
    bio: "Plans logistics for club events and Hacklytics, and works with sponsors.",
  },
  {
    name: "Francisco Valentinotti",
    title: "Co-Director of Logistics",
    bio: "Plans logistics for club events and Hacklytics.",
  },
  {
    name: "Yashika Reddy",
    title: "Director of Events",
    bio: "Books rooms, orders catering and coordinates volunteers for workshops and socials.",
  },
  {
    name: "Sahith Rajesh",
    title: "Co-Director of Content",
    bio: "Runs the bootcamp and Udemy courses, and helps members build ML projects.",
  },
  {
    name: "Victor Gong",
    title: "Co-Director of Content",
    bio: "Runs the bootcamp workshops and helps members finish their projects.",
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
    bio: "The Institute for Data Engineering and Science (IDEaS) is the Georgia Tech lab that oversees DS@GT. It connects government, industry and academia on data science research, and provides our faculty support.",
  },
];

/** Two large entries side by side, as the officers and the faculty are set. */
function Profiles({ people }: { people: Person[] }) {
  return (
    <div className="grid gap-8 md:grid-cols-2 md:gap-12">
      {people.map(({ name, title, bio, href }) => (
        <div key={name}>
          <h3 className={`flex min-h-11 items-center ${TYPE.person}`}>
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
          <p className="mt-1 text-lg font-medium text-[#79C7C5]">{title}</p>
          <p className="mt-2 text-lg leading-normal text-neutral-300">{bio}</p>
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
      <Profiles people={OFFICERS} />
      <ul className="mt-8 nav:mt-10">
        {BOARD.map(({ name, title, bio }) => (
          <li
            key={name}
            className="grid gap-x-6 gap-y-1 border-t border-[#ADE1E5]/15 py-5 md:grid-cols-[300fr_320fr_516fr] md:items-baseline"
          >
            <h3 className={TYPE.row}>{name}</h3>
            <p className="font-medium text-[#79C7C5]">{title}</p>
            <p className="leading-normal text-neutral-300">{bio}</p>
          </li>
        ))}
      </ul>
    </Block>

    <Block id="faculty" title="Faculty">
      <Profiles people={FACULTY} />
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
