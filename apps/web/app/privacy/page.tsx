import type { Metadata } from "next";
import type { ReactNode } from "react";
import PublicPage from "@/components/PublicPage";
import { Block, SiteLink } from "@/components/PublicPage/parts";

import { CONTACT_EMAIL } from "@query/core";

export const metadata: Metadata = {
  title: "Privacy",
  description:
    "What Data Science at Georgia Tech collects on this site and in the member portal, and who sees it.",
  alternates: { canonical: "/privacy" },
};

// Per request, so the deadline bar drops off on time on a new instance too.
export const dynamic = "force-dynamic";

const LINK = "text-white underline underline-offset-4 hover:text-[#79C7C5]";

const SECTIONS: { id: string; title: string; items: ReactNode[] }[] = [
  {
    id: "google",
    title: "Signing in with Google",
    items: [
      "We get your name, email address and profile photo, and the sign-in tokens Google issues with them.",
      "We use them to sign you in and set up your account.",
      "We can't see your Gmail, Drive, Calendar or contacts.",
      "We don't sell it or use it for ads. Your name and email go to sponsors only if you upload a resume.",
      <>
        You can remove our access in your{" "}
        <SiteLink
          href="https://myaccount.google.com/connections"
          className={LINK}
        >
          Google account
        </SiteLink>
        .
      </>,
    ],
  },
  {
    id: "collect",
    title: "What we collect",
    items: [
      "Account: name, email address, photo, and your Discord account if you connect it.",
      "Club: school, major, graduation year, phone, skills, links, events you check in to and projects you apply to.",
      "Hacklytics: what you put in your application. This can include age, gender, race, citizenship, dietary needs, travel and an emergency contact.",
      "Judges and volunteers: contact details, experience and availability.",
      "Your resume, if you upload one.",
      "IP addresses, to limit abuse, and cookies that keep you signed in.",
    ],
  },
  {
    id: "use",
    title: "How we use it",
    items: [
      "To run the club, its events and Hacklytics.",
      "To review applications and email you about them.",
    ],
  },
  {
    id: "share",
    title: "Who sees it",
    items: [
      "Club organizers, and project leads if you apply to their project.",
      "Sponsors and recruiters: your resume, name, email, school, major and graduation year, if you upload a resume.",
      <>
        Major League Hacking: your Hacklytics registration, as you agree to when
        you apply. See the{" "}
        <SiteLink href="https://mlh.io/privacy" className={LINK}>
          MLH privacy policy
        </SiteLink>
        .
      </>,
      "Companies that host the site and send its email, such as Google Cloud and Neon, and Discord if you connect it.",
      "We don't sell your data.",
    ],
  },
  {
    id: "keep",
    title: "How long we keep it",
    items: [
      "Accounts, memberships and event records stay until you ask us to delete them.",
      "Unfinished Hacklytics applications are deleted a year after the event.",
      "You can delete the resume on your profile at any time in Settings.",
    ],
  },
];

export default function Privacy() {
  return (
    <PublicPage title="Privacy" lede="Last updated December 26, 2026.">
      {SECTIONS.map(({ id, title, items }) => (
        <Block key={id} id={id} title={title}>
          <ul className="max-w-3xl list-disc space-y-3 pl-5 text-lg leading-normal text-neutral-300">
            {items.map((item, i) => (
              <li key={i}>{item}</li>
            ))}
          </ul>
        </Block>
      ))}
      <Block id="contact-us" title="See, fix or delete your data">
        <p className="text-lg leading-normal text-neutral-300">
          Email{" "}
          <SiteLink href={`mailto:${CONTACT_EMAIL}`} className={LINK}>
            {CONTACT_EMAIL}
          </SiteLink>
          .
        </p>
      </Block>
    </PublicPage>
  );
}
