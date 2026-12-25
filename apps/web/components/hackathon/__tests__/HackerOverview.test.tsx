// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { HackerOverview, UPCOMING_SHOWN } from "../HackerOverview";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const mocks = vi.hoisted(() => ({
  // What each query answers, by method name; `loading` lists the ones in flight.
  data: {} as Record<string, unknown>,
  loading: new Set<string>(),
}));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: (method: { localName: string }) => ({
    data: mocks.data[method.localName],
    isLoading: mocks.loading.has(method.localName),
  }),
}));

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

vi.mock("next/image", () => ({
  default: ({ src, alt }: { src: string; alt: string }) => (
    <img src={src} alt={alt} />
  ),
}));

// Friday, Feb 26 2027, 10 AM in Atlanta.
const NOW = new Date("2027-02-26T15:00:00Z");

let root: Root;
let host: HTMLDivElement;

function mount(
  props: Partial<React.ComponentProps<typeof HackerOverview>> = {},
) {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() =>
    root.render(
      <HackerOverview
        hackathonId="h1"
        registration={{ registrationStatus: "approved" }}
        now={NOW}
        {...props}
      />,
    ),
  );
}

beforeEach(() => {
  mocks.data = {};
  mocks.loading = new Set();
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const link = (text: string) =>
  [...host.querySelectorAll("a")].find((a) => a.textContent === text);
const panel = (title: string) =>
  [...host.querySelectorAll("section")].find(
    (s) => s.querySelector("h2")?.textContent === title,
  );

describe("HackerOverview panels", () => {
  it("shows the team to an accepted hacker, with announcements and schedule", () => {
    mount();
    expect([...host.querySelectorAll("h2")].map((h) => h.textContent)).toEqual([
      "Team",
      "Announcements",
      "Schedule",
    ]);
  });

  it("leaves team and project out until the hacker is accepted", () => {
    for (const registrationStatus of ["pending", "waitlisted", "rejected"]) {
      mount({ registration: { registrationStatus } });
      expect(
        [...host.querySelectorAll("h2")].map((h) => h.textContent),
      ).toEqual(["Announcements", "Schedule"]);
      act(() => root.unmount());
      host.remove();
    }
    // afterEach unmounts once more.
    mount();
  });

  it("never mentions the club", () => {
    mount();
    expect(host.textContent).not.toMatch(/club|membership/i);
  });
});

describe("HackerOverview team", () => {
  it("invites someone with no team to find one", () => {
    mount();
    expect(panel("Team")?.textContent).toContain("not on a team yet");
    expect(link("Find a team")?.getAttribute("href")).toBe("?tab=TEAMS");
    expect(link("Manage team")).toBeUndefined();
  });

  it("names the team, counts it and lists who is on it", () => {
    mocks.data.list = {
      items: [
        { id: "other", name: "Not mine", participants: [], currentMembers: 1 },
        {
          id: "t1",
          name: "Gradient Descenders",
          captainId: "u1",
          currentMembers: 2,
          participants: [
            {
              userId: "u1",
              user: { name: "Ada Lovelace", school: "Georgia Tech" },
            },
            { userId: "u2", user: { name: "Grace Hopper", image: "/g.png" } },
          ],
        },
      ],
    };
    mount({ registration: { registrationStatus: "approved", teamId: "t1" } });

    const team = panel("Team");
    expect(team?.textContent).toContain("Gradient Descenders");
    expect(team?.textContent).toContain("2 members");
    expect(team?.textContent).toContain("Ada Lovelace");
    expect(team?.textContent).toContain("Grace Hopper");
    expect(team?.textContent).toContain("Captain");
    expect(team?.textContent).not.toContain("Not mine");
    // A member's school is a muted second line; nothing when it is absent.
    const rows = team?.querySelectorAll("li");
    expect(rows?.[0]?.textContent).toContain("Georgia Tech");
    expect(rows?.[1]?.textContent).toBe("Grace Hopper");
    // The initials stand in until a photo exists.
    expect(team?.textContent).toContain("AL");
    expect(team?.querySelector("img")?.getAttribute("src")).toBe("/g.png");
    expect(link("Manage team")?.getAttribute("href")).toBe("?tab=TEAMS");
  });

  it("says the team's name and size from the registration while the list loads", () => {
    mocks.loading.add("list");
    mount({
      registration: {
        registrationStatus: "approved",
        teamId: "t1",
        team: { name: "Gradient Descenders", currentMembers: 1 },
      },
    });
    expect(panel("Team")?.textContent).toContain("Gradient Descenders");
    expect(panel("Team")?.textContent).toContain("1 member");
    expect(panel("Team")?.textContent).not.toContain("1 members");
  });
});

describe("HackerOverview project", () => {
  const checkedIn = { registrationStatus: "checked_in" };

  it("names a filed project, with no way to file or edit one", () => {
    mocks.data.mySubmission = { value: { name: "Bloom", status: "submitted" } };
    mount({ registration: checkedIn });

    expect(panel("Project")?.textContent).toContain("Bloom");
    expect(host.querySelector('a[href^="/submit"]')).toBeNull();
  });

  it("draws no project panel for a draft, nothing filed, or before check-in", () => {
    mocks.data.mySubmission = { value: { name: "Bloom", status: "draft" } };
    mount({ registration: checkedIn });
    expect(panel("Project")).toBeUndefined();

    act(() => root.unmount());
    host.remove();
    mocks.data.mySubmission = {};
    mount({ registration: checkedIn });
    expect(panel("Project")).toBeUndefined();

    act(() => root.unmount());
    host.remove();
    mocks.data.mySubmission = { value: { name: "Bloom", status: "submitted" } };
    mount();
    expect(panel("Project")).toBeUndefined();
  });
});

describe("HackerOverview schedule", () => {
  const at = (hours: number) =>
    new Date(NOW.getTime() + hours * 3_600_000).toISOString();
  const event = (
    id: string,
    start: number,
    end: number,
    location = "Klaus",
  ) => ({
    id,
    name: `Event ${id}`,
    location,
    startTime: at(start),
    endTime: at(end),
  });

  it("lists the next few events with day, time and room", () => {
    mocks.data.getEvents = {
      items: [event("a", 7, 8), event("b", 9, 10, "Room 2")],
    };
    mount();
    const schedule = panel("Schedule");
    expect(schedule?.textContent).toContain("Event a");
    expect(schedule?.textContent).toMatch(/Fri.*5:00.PM.*Klaus/);
    expect(schedule?.textContent).toMatch(/Fri.*7:00.PM.*Room 2/);
    expect(link("Full schedule")?.getAttribute("href")).toBe("?tab=SCHEDULE");
  });

  it("skips what is over and stops at three", () => {
    mocks.data.getEvents = {
      items: [
        event("over", -5, -4),
        event("live", -1, 1),
        event("a", 2, 3),
        event("b", 3, 4),
        event("c", 4, 5),
      ],
    };
    mount();
    const text = panel("Schedule")?.textContent ?? "";
    expect(text).not.toContain("Event over");
    expect(text).toContain("Event live");
    expect(text).toContain("Event b");
    expect(text).not.toContain("Event c");
    expect(UPCOMING_SHOWN).toBe(3);
  });

  it("says so when nothing is posted, or nothing is left", () => {
    mocks.data.getEvents = { items: [] };
    mount();
    expect(panel("Schedule")?.textContent).toContain("hasn't been posted yet");

    act(() => root.unmount());
    host.remove();
    mocks.data.getEvents = { items: [event("over", -5, -4)] };
    mount();
    expect(panel("Schedule")?.textContent).toContain(
      "Nothing left on the schedule.",
    );
  });
});
