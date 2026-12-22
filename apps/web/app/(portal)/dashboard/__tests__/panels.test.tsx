// @vitest-environment jsdom
import type { HackathonNextStep } from "@/lib/hackathon-next-step";
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { PanelEdition, PanelRegistration } from "../HackathonPanel";
import { ClubPanel } from "../ClubPanel";
import { HackathonPanel } from "../HackathonPanel";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

vi.mock("next/link", () => ({
  default: ({
    href,
    className,
    children,
  }: {
    href: string;
    className?: string;
    children: React.ReactNode;
  }) => (
    <a href={href} className={className}>
      {children}
    </a>
  ),
}));

// A Friday in the venue's December, noon in Atlanta.
const NOW = new Date("2026-12-18T17:00:00Z");

let root: Root;
let host: HTMLDivElement;

function mount(node: React.ReactElement) {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(node));
}

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const link = (text: string) =>
  [...host.querySelectorAll("a")].find((a) => a.textContent === text);

const OPEN: PanelEdition = {
  id: "h1",
  name: "Hacklytics 2027",
  status: "open",
  location: "Klaus",
  startDate: "2027-02-26T14:00:00Z",
  endDate: "2027-02-28T17:00:00Z",
  registrationDeadline: "2027-02-20T05:00:00Z",
};

const PASS: HackathonNextStep = {
  step: "pass",
  label: "Show your check-in pass",
  detail: "Have it scanned at the door.",
  href: "/hackathons/hacklytics-2027?tab=SCHEDULE",
};

const REVIEW: HackathonNextStep = {
  step: "review",
  label: "Waiting on a decision",
  detail: "An organizer is reviewing your application.",
  href: "/hackathons/hacklytics-2027?tab=INFO",
  passive: true,
};

const REGISTRATION: PanelRegistration = {
  registrationStatus: "approved",
  team: { name: "Gradient Descenders", currentMembers: 3 },
  hackathon: {
    name: "Hacklytics 2027",
    startDate: "2027-02-26T14:00:00Z",
    endDate: "2027-02-28T17:00:00Z",
  },
};

function hackathonPanel(
  props: Partial<React.ComponentProps<typeof HackathonPanel>> = {},
) {
  return (
    <HackathonPanel
      loading={false}
      registration={undefined}
      projectSubmitted={false}
      nextStep={null}
      stepLoading={false}
      editions={[]}
      pastRegistrations={[]}
      now={NOW}
      {...props}
    />
  );
}

describe("HackathonPanel for someone not registered", () => {
  it("offers the open edition with a filled Register button, not an empty list", () => {
    mount(hackathonPanel({ editions: [OPEN] }));

    expect(host.textContent).toContain("Hacklytics 2027");
    expect(host.textContent).toContain("Feb 26 – 28, 2027");
    const register = link("Register");
    expect(register?.getAttribute("href")).toBe("/hackathons/hacklytics-2027");
    expect(register?.className).toContain("bg-accent");
    expect(host.textContent).not.toContain("No hackathons are open");
  });

  it("fills only the first Register button when several are open", () => {
    mount(
      hackathonPanel({
        editions: [OPEN, { ...OPEN, id: "h2", name: "Hacklytics Fall" }],
      }),
    );
    const buttons = [...host.querySelectorAll("a")].filter(
      (a) => a.textContent === "Register",
    );
    expect(buttons).toHaveLength(2);
    expect(buttons[0]?.className).toContain("bg-accent");
    expect(buttons[1]?.className).not.toContain("bg-accent");
  });

  it("does not offer an edition whose deadline has passed", () => {
    mount(
      hackathonPanel({
        editions: [{ ...OPEN, registrationDeadline: "2026-12-01T05:00:00Z" }],
      }),
    );
    expect(link("Register")).toBeUndefined();
    expect(host.textContent).toContain("No hackathons are open right now");
  });

  it("lists an announced edition as opening soon, with a way to join the interest list", () => {
    mount(hackathonPanel({ editions: [{ ...OPEN, status: "announced" }] }));
    expect(host.textContent).toContain("Opens soon");
    expect(link("Join the interest list")).toBeDefined();
    expect(link("Register")).toBeUndefined();
  });

  it("says plainly when nothing is open, with a next step", () => {
    mount(hackathonPanel());
    expect(host.textContent).toContain("No hackathons are open right now");
    expect(link("Browse hackathons")?.getAttribute("href")).toBe("/hackathons");
  });

  it("draws a placeholder, not an empty state, while it loads", () => {
    mount(hackathonPanel({ loading: true }));
    expect(host.textContent).not.toContain("No hackathons are open");
    expect(link("Register")).toBeUndefined();
  });
});

describe("HackathonPanel for a registered hacker", () => {
  it("leads with the next step as the one filled button, and a quiet details link", () => {
    mount(
      hackathonPanel({
        registration: REGISTRATION,
        venue: "Klaus",
        nextStep: PASS,
      }),
    );

    expect(host.textContent).toContain("Accepted");
    expect(host.textContent).toContain("Feb 26 – 28, 2027 · Klaus");
    const next = link("Show your check-in pass");
    expect(next?.getAttribute("href")).toBe(PASS.href);
    expect(next?.className).toContain("bg-accent");
    expect(link("View hackathon details")?.getAttribute("href")).toBe(
      "/hackathons/hacklytics-2027",
    );
  });

  it("shows the team and whether a project is filed", () => {
    mount(hackathonPanel({ registration: REGISTRATION, nextStep: PASS }));
    expect(host.textContent).toContain("Gradient Descenders");
    expect(host.textContent).toContain("3 members");
    expect(host.textContent).toContain("Not submitted yet");

    act(() => root.unmount());
    host.remove();
    mount(
      hackathonPanel({
        registration: REGISTRATION,
        projectSubmitted: true,
        nextStep: PASS,
      }),
    );
    expect(host.textContent).toContain("Submitted");
    expect(host.textContent).not.toContain("Not submitted yet");
  });

  it("says no team yet, and leaves out the project, until accepted", () => {
    mount(
      hackathonPanel({
        registration: {
          ...REGISTRATION,
          registrationStatus: "pending",
          team: null,
        },
        nextStep: REVIEW,
      }),
    );
    expect(host.textContent).toContain("Under review");
    expect(host.textContent).toContain("No team yet");
    expect(host.textContent).not.toContain("Project");
  });

  it("draws a step with nothing to act on as text, not a filled button", () => {
    mount(
      hackathonPanel({
        registration: { ...REGISTRATION, registrationStatus: "pending" },
        nextStep: REVIEW,
      }),
    );
    // The detail leans on the label, so the label is there too.
    expect(host.textContent).toContain("Waiting on a decision");
    expect(host.textContent).toContain(
      "An organizer is reviewing your application.",
    );
    expect(host.querySelector("a.bg-accent")).toBeNull();
  });

  it("lists past editions under the current one", () => {
    mount(
      hackathonPanel({
        registration: REGISTRATION,
        nextStep: PASS,
        pastRegistrations: [
          {
            id: "r0",
            name: "Hacklytics 2026",
            status: "checked_in",
            slug: "hacklytics-2026",
          },
        ],
      }),
    );
    expect(host.textContent).toContain("Past hackathons");
    expect(link("Hacklytics 2026Checked in")?.getAttribute("href")).toBe(
      "/hackathons/hacklytics-2026?tab=INFO",
    );
  });

  it("never mentions the club or membership", () => {
    mount(
      hackathonPanel({
        registration: REGISTRATION,
        nextStep: PASS,
        editions: [OPEN],
      }),
    );
    expect(host.textContent).not.toMatch(/club|membership/i);

    act(() => root.unmount());
    host.remove();
    mount(hackathonPanel({ editions: [] }));
    expect(host.textContent).not.toMatch(/club|membership/i);
  });
});

const NEXT_EVENT = {
  id: "e1",
  title: "Spring Social",
  date: "2026-12-21T16:51:00Z",
  place: "Tech Green",
};

const MEMBER = {
  isMember: true,
  hasLapsed: false,
  expiresAt: "2027-10-19T12:00:00Z",
  daysRemaining: 300,
};

function clubPanel(
  props: Partial<React.ComponentProps<typeof ClubPanel>> = {},
) {
  return (
    <ClubPanel
      loading={false}
      next={NEXT_EVENT}
      membership={MEMBER}
      now={NOW}
      {...props}
    />
  );
}

describe("ClubPanel", () => {
  it("shows the next club event with its time and place", () => {
    mount(clubPanel());
    expect(host.textContent).toContain("Next club event");
    expect(host.textContent).toContain("Spring Social");
    expect(host.textContent).toContain("Mon, Dec 21, 11:51 AM · Tech Green");
    expect(host.textContent).toContain("Upcoming");
  });

  it("calls an event on today's date Today", () => {
    mount(clubPanel({ next: { ...NEXT_EVENT, date: "2026-12-18T23:00:00Z" } }));
    expect(host.textContent).toContain("Today");
    expect(host.textContent).not.toContain("Upcoming");
  });

  it("calls a meeting from an earlier day that is still listed Check-in open", () => {
    mount(clubPanel({ next: { ...NEXT_EVENT, date: "2026-12-17T23:00:00Z" } }));
    expect(host.textContent).toContain("Check-in open");
    expect(host.textContent).not.toContain("Upcoming");
  });

  it("says so when no club event is scheduled", () => {
    mount(clubPanel({ next: undefined }));
    expect(host.textContent).toContain("No club events are scheduled yet.");
  });

  it("shows an active member's term, in long form", () => {
    mount(clubPanel());
    expect(host.textContent).toContain("Active until October 19, 2027");
    expect(host.textContent).not.toContain("days left");
    expect(link("Join the club")).toBeUndefined();
  });

  it("warns once the term is nearly over", () => {
    mount(clubPanel({ membership: { ...MEMBER, daysRemaining: 12 } }));
    expect(host.textContent).toContain("12 days left");
  });

  it("invites a non-member to join, linking to the membership block on /club", () => {
    mount(clubPanel({ membership: { isMember: false, hasLapsed: false } }));
    expect(host.textContent).toContain("Not a member");
    const join = link("Join the club");
    expect(join?.getAttribute("href")).toBe("/club#membership");
    expect(join?.className).toContain("bg-accent");
    expect(join?.className).toContain("w-full");
  });

  it("offers a lapsed member Renew on the same block", () => {
    mount(clubPanel({ membership: { isMember: false, hasLapsed: true } }));
    expect(host.textContent).toContain("Lapsed");
    expect(link("Renew")?.getAttribute("href")).toBe("/club#membership");
    expect(link("Renew")?.className).toContain("bg-accent");
  });

  it("keeps Check in open to a member as a secondary button", () => {
    mount(clubPanel());
    const checkIn = link("Check in");
    expect(checkIn?.getAttribute("href")).toBe("/club#checkin");
    expect(checkIn?.className).not.toContain("bg-accent");
    expect(link("View all club events")?.getAttribute("href")).toBe(
      "/club#upcoming",
    );
  });

  it("keeps Check in open to someone who is not a member", () => {
    mount(clubPanel({ membership: { isMember: false, hasLapsed: false } }));
    expect(link("Check in")?.getAttribute("href")).toBe("/club#checkin");
    expect(link("Check in")?.className).not.toContain("bg-accent");
  });

  it("never mentions the hackathon", () => {
    mount(clubPanel());
    expect(host.textContent).not.toMatch(/hackathon|hacklytics/i);
  });
});
