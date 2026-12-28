import * as React from "react";
import HomeBootcamp from "@/components/HomeBootcamp";
import { renderToStaticMarkup } from "react-dom/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import BootcampPage from "../bootcamp/page";
import EventsPage from "../events/page";

Object.assign(globalThis, { React });

const state = vi.hoisted(() => ({ term: "" }));

vi.mock("@/lib/bootcamp-sessions.server", () => ({
  loadBootcampSessions: async () => ({ term: state.term, sessions: [] }),
}));
vi.mock("@/lib/rpc/public", () => ({
  publicClient: () => ({ events: async () => ({ upcoming: [], past: [] }) }),
  lastGood: (_key: string, read: () => unknown) => read(),
  unreachable: (_error: unknown, _what: string, fallback: unknown) => fallback,
}));
vi.mock("@/components/PublicPage", () => ({
  default: ({
    lede,
    children,
  }: {
    lede: React.ReactNode;
    children: React.ReactNode;
  }) => (
    <main>
      <p>{lede}</p>
      {children}
    </main>
  ),
}));
vi.mock("@/components/Photo", () => ({ default: () => null }));
vi.mock("next/image", () => ({ default: () => null }));
vi.mock("next/link", () => ({
  default: ({
    href,
    children,
  }: {
    href: string;
    children: React.ReactNode;
  }) => <a href={href}>{children}</a>,
}));

// Wording that only makes sense while sessions are being scheduled.
const WAITING = /not (been |yet )?posted|not posted yet|to be announced/i;

const bootcamp = async () => renderToStaticMarkup(await BootcampPage());
const events = async () => renderToStaticMarkup(await EventsPage());

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2027-02-01T17:00:00Z"));
});
afterEach(() => {
  vi.useRealTimers();
});

describe("the public pages in spring", () => {
  beforeEach(() => {
    state.term = "2027-spring";
  });

  it("describes /bootcamp as the fall recordings, with the syllabus", async () => {
    const html = await bootcamp();

    expect(html).toContain("Fall 2026 recordings");
    expect(html).toContain("It is taught in person each fall.");
    expect(html).toContain("Syllabus");
    expect(html).not.toContain(">Sessions<");
    expect(html).not.toMatch(WAITING);
  });

  it("says on /events that the recordings open weekly", async () => {
    const html = await events();

    expect(html).toContain(
      "The Fall 2026 bootcamp recordings open one week at a time.",
    );
    expect(html).not.toMatch(WAITING);
  });

  it("says the same in the home page's bootcamp section", () => {
    const html = renderToStaticMarkup(
      <HomeBootcamp
        nextSession={null}
        termOver={false}
        recordings="2026-fall"
      />,
    );

    expect(html).toContain(
      "The Fall 2026 bootcamp recordings open one week at a time.",
    );
    expect(html).not.toMatch(WAITING);
  });
});

describe("the public pages when the backend names no term", () => {
  beforeEach(() => {
    state.term = "";
  });

  it("renders them as for a fall with nothing posted", async () => {
    expect(await bootcamp()).toContain("have not been posted yet");
    expect(await events()).toContain("Dates for this term are not posted yet.");
  });
});
