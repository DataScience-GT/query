// @vitest-environment jsdom
import type { HackathonNextStep } from "@/lib/hackathon-next-step";
import type * as ConnectQuery from "@connectrpc/connect-query";
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import type { HomeEdition, HomeRegistration } from "../HackathonHome";
import { ClubHome } from "../ClubHome";
import { HackathonHome } from "../HackathonHome";
import { JoinHome } from "../JoinHome";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const mocks = vi.hoisted(() => ({
  // What each query answers, by "Service.method".
  data: {} as Record<string, unknown>,
  join: vi.fn(),
  joined: undefined as (() => Promise<void>) | undefined,
  invalidate: vi.fn(),
  push: vi.fn(),
  scan: vi.fn(),
  userName: "Ada Lovelace" as string | null,
}));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<typeof ConnectQuery>()),
  useQuery: (method: { localName: string; parent: { name: string } }) => ({
    data: mocks.data[`${method.parent.name}.${method.localName}`],
    isLoading: false,
  }),
  useMutation: (
    _method: unknown,
    options: { onSuccess: () => Promise<void> },
  ) => {
    mocks.joined = options.onSuccess;
    return { mutate: mocks.join, isPending: false, error: null };
  },
}));
vi.mock("next-auth/react", () => ({
  useSession: () => ({
    data: { user: { id: "u1", name: mocks.userName } },
    status: "authenticated",
  }),
}));
vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: mocks.push }),
}));
vi.mock("next/dynamic", () => ({ default: () => () => <p>member pass</p> }));
vi.mock("@/lib/use-invalidate-membership", () => ({
  useInvalidateMembership: () => mocks.invalidate,
}));
vi.mock("@/components/portal/EventCheckIn", () => ({
  useEventCheckIn: () => ({
    openScanner: mocks.scan,
    scannerOpen: false,
    modals: null,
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

function remount(node: React.ReactElement) {
  act(() => root.unmount());
  host.remove();
  mount(node);
}

beforeEach(() => {
  mocks.data = {};
  mocks.userName = "Ada Lovelace";
  mocks.join.mockClear();
  mocks.push.mockClear();
  mocks.invalidate.mockClear();
  mocks.scan.mockClear();
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const link = (text: string) =>
  [...host.querySelectorAll("a")].find((a) => a.textContent === text);
const button = (text: string) =>
  [...host.querySelectorAll("button")].find((b) => b.textContent === text);
const press = (text: string) =>
  act(() => {
    const found = button(text);
    if (!found) throw new Error(`no button "${text}"`);
    found.click();
  });
const primary = () =>
  [...host.querySelectorAll("a, button")].filter((el) =>
    el.className.includes("bg-accent "),
  );

const OPEN: HomeEdition = {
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
  label: "Show pass",
  detail: "Have it scanned at the door.",
  href: "/hackathons/hacklytics-2027?tab=SCHEDULE",
};

const WAITLIST: HackathonNextStep = {
  step: "status",
  detail: "Watch your email.",
  href: "/hackathons/hacklytics-2027?tab=INFO",
  passive: true,
};

const REGISTRATION: HomeRegistration = {
  registrationStatus: "approved",
  team: { name: "Gradient Descenders", currentMembers: 3 },
  hackathon: {
    name: "Hacklytics 2027",
    startDate: "2027-02-26T14:00:00Z",
    endDate: "2027-02-28T17:00:00Z",
  },
};

function hackathonHome(
  props: Partial<React.ComponentProps<typeof HackathonHome>> = {},
) {
  return (
    <HackathonHome
      alone
      loading={false}
      registration={undefined}
      nextStep={null}
      stepLoading={false}
      editions={[]}
      pastRegistrations={[]}
      now={NOW}
      {...props}
    />
  );
}

describe("HackathonHome for someone not registered", () => {
  it("headlines the open edition with Register", () => {
    mount(hackathonHome({ editions: [OPEN] }));

    expect(host.querySelector("h1")?.textContent).toBe("Hacklytics 2027");
    expect(host.textContent).toContain("Feb 26 – 28, 2027");
    expect(host.textContent).toContain("Applications close");
    expect(link("Register")?.getAttribute("href")).toBe(
      "/hackathons/hacklytics-2027",
    );
  });

  it("lists any further open edition under the first", () => {
    mount(
      hackathonHome({
        editions: [OPEN, { ...OPEN, id: "h2", name: "Hacklytics Fall" }],
      }),
    );
    expect(
      host.querySelector('a[href="/hackathons/hacklytics-fall"]'),
    ).not.toBeNull();
  });

  it("does not offer an edition whose deadline has passed", () => {
    mount(
      hackathonHome({
        editions: [{ ...OPEN, registrationDeadline: "2026-12-01T05:00:00Z" }],
      }),
    );
    expect(link("Register")).toBeUndefined();
    expect(host.textContent).toContain("No open hackathons");
    expect(link("All hackathons")?.getAttribute("href")).toBe("/hackathons");
  });

  it("offers the interest list for an announced edition", () => {
    mount(hackathonHome({ editions: [{ ...OPEN, status: "announced" }] }));
    expect(host.textContent).toContain("Opens soon");
    expect(link("Join interest list")).toBeDefined();
    expect(link("Register")).toBeUndefined();
  });

  it("claims nothing while it loads", () => {
    mount(hackathonHome({ loading: true }));
    expect(host.textContent).not.toContain("No open hackathons");
    expect(link("Register")).toBeUndefined();
  });

  it("does not say none are open when the list was not read", () => {
    mount(hackathonHome({ editions: undefined }));
    expect(host.textContent).not.toContain("No open hackathons");
    expect(link("All hackathons")?.getAttribute("href")).toBe("/hackathons");
  });
});

describe("HackathonHome for a registered hacker", () => {
  it("leads with the next step as the one filled button", () => {
    mount(
      hackathonHome({
        registration: REGISTRATION,
        venue: "Klaus",
        nextStep: PASS,
      }),
    );

    expect(host.textContent).toContain("Accepted");
    expect(host.textContent).toContain("Klaus");
    expect(link("Show pass")?.getAttribute("href")).toBe(PASS.href);
    expect(primary()).toHaveLength(1);
  });

  it("shows the team and the way to the schedule, and no project", () => {
    mount(hackathonHome({ registration: REGISTRATION, nextStep: PASS }));
    expect(host.textContent).toContain("Gradient Descenders");
    expect(host.textContent).toContain("3 members");
    expect(
      host.querySelector('a[href="/hackathons/hacklytics-2027?tab=SCHEDULE"]'),
    ).not.toBeNull();
    expect(host.textContent).not.toMatch(/project|submit/i);
  });

  it("says no team", () => {
    mount(hackathonHome({ registration: { ...REGISTRATION, team: null } }));
    expect(host.textContent).toContain("No team");
  });

  it("draws a step with nothing to act on as text, not a button", () => {
    mount(hackathonHome({ registration: REGISTRATION, nextStep: WAITLIST }));
    expect(host.textContent).toContain("Watch your email.");
    expect(primary()).toHaveLength(0);
  });

  it("lists past editions", () => {
    mount(
      hackathonHome({
        registration: REGISTRATION,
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
    expect(
      host.querySelector('a[href="/hackathons/hacklytics-2026?tab=INFO"]')
        ?.textContent,
    ).toContain("Hacklytics 2026");
  });

  it("keeps only the team and Details over the club", () => {
    mount(hackathonHome({ alone: false, registration: REGISTRATION }));
    expect(host.textContent).toContain("Gradient Descenders, 3 members");
    expect(link("Details")?.getAttribute("href")).toBe(
      "/hackathons/hacklytics-2027",
    );
    expect(host.textContent).not.toContain("Schedule");
  });

  it("never mentions the club or membership by itself", () => {
    mount(
      hackathonHome({
        registration: REGISTRATION,
        nextStep: PASS,
        editions: [OPEN],
      }),
    );
    expect(host.textContent).not.toMatch(/club|membership/i);
  });
});

const EVENT = {
  id: "e1",
  kind: "club",
  status: "upcoming",
  title: "Spring Social",
  eventDate: "2026-12-21T16:51:00Z",
  location: "Tech Green",
};

const MEMBER = {
  isMember: true,
  hasLapsed: false,
  expiresAt: "2027-10-19T12:00:00Z",
  daysRemaining: 300,
};

const NON_MEMBER = { isMember: false, hasLapsed: false };

function clubHome(props: Partial<React.ComponentProps<typeof ClubHome>> = {}) {
  return <ClubHome alone membership={MEMBER} now={NOW} {...props} />;
}

describe("ClubHome", () => {
  beforeEach(() => {
    mocks.data["ClubEventService.list"] = { items: [EVENT] };
    mocks.data["MemberService.myPass"] = { pass: { passCode: "abc" } };
  });

  it("headlines the next club event with its place", () => {
    mount(clubHome());
    expect(host.querySelector("h1")?.textContent).toBe("Spring Social");
    expect(host.textContent).toContain("Monday, December 21");
    expect(host.textContent).toContain("Tech Green");
  });

  it("calls an event on today's date Today, and an open earlier one by that", () => {
    mocks.data["ClubEventService.list"] = {
      items: [{ ...EVENT, eventDate: "2026-12-18T23:00:00Z" }],
    };
    mount(clubHome());
    expect(host.textContent).toContain("Today");

    mocks.data["ClubEventService.list"] = {
      items: [{ ...EVENT, status: "open", eventDate: "2026-12-17T23:00:00Z" }],
    };
    remount(clubHome());
    expect(host.textContent).toContain("Check-in open");
  });

  it("says so when no club event is scheduled", () => {
    mocks.data["ClubEventService.list"] = { items: [] };
    mount(clubHome());
    expect(host.querySelector("h1")?.textContent).toBe("Club");
    expect(host.textContent).toContain("No events yet");
  });

  it("gives a member with a pass Show pass first and Scan code beside it", () => {
    mount(clubHome());
    expect(primary().map((el) => el.textContent)).toEqual(["Show pass"]);
    press("Show pass");
    expect(host.textContent).toContain("member pass");
    press("Scan code");
    expect(mocks.scan).toHaveBeenCalled();
  });

  it("links All events to the full calendar", () => {
    mount(clubHome());
    expect(link("All events")?.getAttribute("href")).toBe("/events");
  });

  it("shows an active member's term and no way to join", () => {
    mount(clubHome());
    expect(host.textContent).toContain("Member active until October 19, 2027");
    expect(host.textContent).not.toContain("days left");
    expect(button("Join the club")).toBeUndefined();
    expect(button("Renew")).toBeUndefined();
  });

  it("offers Renew once the term is nearly over", () => {
    mount(clubHome({ membership: { ...MEMBER, daysRemaining: 12 } }));
    expect(host.textContent).toContain("12 days left");
    press("Renew");
    expect(mocks.join).toHaveBeenCalledWith({ bootcamp: false });
  });

  it("joins a non-member in one press, scanning still open to them", () => {
    mocks.data["MemberService.myPass"] = {};
    mount(clubHome({ membership: NON_MEMBER }));
    press("Join the club");
    expect(mocks.join).toHaveBeenCalledWith({ bootcamp: false });
    expect(button("Scan code")).toBeDefined();
  });

  it("offers a lapsed member Renew", () => {
    mount(
      clubHome({
        membership: {
          isMember: false,
          hasLapsed: true,
          expiresAt: "2026-08-01T12:00:00Z",
        },
      }),
    );
    expect(host.textContent).toContain("Lapsed on August 1, 2026");
    expect(primary().map((el) => el.textContent)).toEqual(["Renew"]);
  });

  it("shows applications as Joined or Pending, else None", () => {
    mocks.data["InitiativeService.myApplications"] = {
      items: [{ id: "a1", title: "Atlas", myStatus: "pending" }],
    };
    mocks.data["SubteamService.myApplications"] = { items: [] };
    mount(clubHome());
    expect(host.querySelector('a[href="/initiatives"]')?.textContent).toContain(
      "AtlasPending",
    );
    expect(host.querySelector('a[href="/subteams"]')?.textContent).toContain(
      "None",
    );
  });

  const row = (href: string) =>
    host.querySelector(`a[href="${href}"]`)?.textContent;

  it("leaves a row blank when its read has no data, not None or 0", () => {
    mount(clubHome());
    expect(row("/initiatives")).toBe("Club projects");
    expect(row("/subteams")).toBe("Subteams");
    expect(row("/club#history")).toBe("Check-ins");
  });

  it("says None and 0 once the reads answer with nothing", () => {
    mocks.data["InitiativeService.myApplications"] = { items: [] };
    mocks.data["SubteamService.myApplications"] = { items: [] };
    mocks.data["ClubEventService.myStats"] = { totalEvents: 0 };
    mount(clubHome());
    expect(row("/initiatives")).toBe("Club projectsNone");
    expect(row("/subteams")).toBe("SubteamsNone");
    expect(row("/club#history")).toBe("Check-ins0");
  });

  it("points at an open edition in one line, and only then", () => {
    mount(clubHome());
    expect(host.textContent).not.toMatch(/hackathon|hacklytics/i);

    remount(clubHome({ edition: OPEN }));
    expect(link("Register")?.getAttribute("href")).toBe(
      "/hackathons/hacklytics-2027",
    );
  });

  it("takes a second heading level under the hackathon", () => {
    mount(clubHome({ alone: false }));
    expect(host.querySelector("h1")).toBeNull();
    expect(host.querySelector("h2")?.textContent).toBe("Club");
    expect(host.querySelector("h3")?.textContent).toBe("Spring Social");
  });
});

describe("JoinHome", () => {
  it("offers the club and the open hackathon", () => {
    mount(<JoinHome editions={[OPEN]} now={NOW} />);
    expect(button("Join the club")).toBeDefined();
    expect(link("Register")?.getAttribute("href")).toBe(
      "/hackathons/hacklytics-2027",
    );
  });

  it("points at all hackathons when none is open", () => {
    mount(<JoinHome editions={[]} now={NOW} />);
    expect(link("All hackathons")?.getAttribute("href")).toBe("/hackathons");
  });

  it("holds the hackathon card back while the list loads", () => {
    mount(<JoinHome editions={[]} loading now={NOW} />);
    expect(link("All hackathons")).toBeUndefined();
    expect(button("Join the club")).toBeDefined();
  });

  it("asks an account with no name for one after joining", async () => {
    mocks.userName = null;
    mount(<JoinHome editions={[]} now={NOW} />);
    await act(async () => {
      await mocks.joined?.();
    });
    expect(mocks.invalidate).toHaveBeenCalled();
    expect(mocks.push).toHaveBeenCalledWith("/club#membership");
  });

  it("stays put for an account with a name", async () => {
    mount(<JoinHome editions={[]} now={NOW} />);
    await act(async () => {
      await mocks.joined?.();
    });
    expect(mocks.invalidate).toHaveBeenCalled();
    expect(mocks.push).not.toHaveBeenCalled();
  });
});
