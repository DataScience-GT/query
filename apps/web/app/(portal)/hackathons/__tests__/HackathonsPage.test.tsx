// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import HackathonsPage from "../HackathonsPage";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const mocks = vi.hoisted(() => ({
  data: {} as Record<string, unknown>,
}));

vi.mock("next-auth/react", () => ({
  useSession: () => ({ status: "authenticated", data: { user: {} } }),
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

vi.mock("@/lib/use-login-redirect", () => ({ useLoginRedirect: () => {} }));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<Record<string, unknown>>()),
  useQuery: (method: { localName: string }) => ({
    data: mocks.data[method.localName],
    isLoading: false,
  }),
}));

let root: Root;
let host: HTMLDivElement;

function mount() {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(<HackathonsPage />));
}

// Dates far ahead, so "open" never turns into "past" as the calendar moves.
const edition = (id: string, over: Record<string, unknown> = {}) => ({
  id,
  name: `Edition ${id}`,
  status: "open",
  theme: null,
  description: null,
  location: "Klaus",
  startDate: "2099-12-17T14:00:00Z",
  endDate: "2099-12-19T22:00:00Z",
  registrationDeadline: "2099-12-01T05:00:00Z",
  maxParticipants: null,
  currentParticipants: 0,
  ...over,
});

beforeEach(() => {
  mocks.data = {
    myRegistrations: { items: [] },
    myProjects: { items: [] },
  };
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const actions = (text: string) =>
  [...host.querySelectorAll("a")].filter((a) => a.textContent === text);

describe("HackathonsPage browse", () => {
  it("says judge applications are closed instead of inviting more", () => {
    mocks.data.list = {
      items: [edition("a", { judgeApplicationsClosed: true })],
    };
    mount();
    expect(host.textContent).toContain("Judge applications closed");
    expect(host.querySelector('a[href="/judge/register"]')).toBeNull();
  });

  it("fills only the first Register button, so the page has one primary", () => {
    mocks.data.list = { items: [edition("a"), edition("b"), edition("c")] };
    mount();
    const buttons = actions("Register");
    expect(buttons).toHaveLength(3);
    expect(buttons[0]?.className).toContain("bg-accent");
    expect(buttons[1]?.className).not.toContain("bg-accent");
    expect(buttons[2]?.className).not.toContain("bg-accent");
  });

  it("skips editions the person is already in when choosing the primary", () => {
    mocks.data.list = { items: [edition("a"), edition("b")] };
    mocks.data.myRegistrations = {
      items: [
        {
          id: "r1",
          hackathonId: "a",
          registrationStatus: "approved",
          hackathon: { name: "Edition a" },
        },
      ],
    };
    mount();
    expect(actions("Open")[0]?.className).not.toContain("bg-accent ");
    expect(actions("Register")[0]?.className).toContain("bg-accent");
    expect(host.textContent).toContain("Accepted");
    expect(
      [...host.querySelectorAll("a")]
        .find((a) => a.textContent === "My Edition a")
        ?.getAttribute("href"),
    ).toBe("/hackathons/edition-a");
  });

  it("gives a rejected hacker no My chip", () => {
    mocks.data.list = { items: [edition("a")] };
    mocks.data.myRegistrations = {
      items: [
        {
          id: "r1",
          hackathonId: "a",
          registrationStatus: "rejected",
          hackathon: { name: "Edition a" },
        },
      ],
    };
    mount();
    expect(host.textContent).not.toContain("My Edition a");
  });

  it("offers Register only while applications are open", () => {
    mocks.data.list = {
      items: [
        edition("late", { registrationDeadline: "2020-01-01T05:00:00Z" }),
        edition("done", { status: "completed" }),
      ],
    };
    mount();
    expect(actions("Register")).toHaveLength(0);
    expect(actions("Open")).toHaveLength(2);
    // The finished one is listed under Past.
    expect(host.querySelector("#past-title")?.textContent).toBe("Past");
    expect(host.textContent).not.toContain("spots taken");
  });

  it("counts spots only while applications are open", () => {
    mocks.data.list = {
      items: [
        edition("a", { maxParticipants: 100, currentParticipants: 40 }),
        edition("late", {
          maxParticipants: 100,
          currentParticipants: 90,
          registrationDeadline: "2020-01-01T05:00:00Z",
        }),
      ],
    };
    mount();
    expect(host.textContent).toContain("40 of 100 spots taken");
    expect(host.textContent).not.toContain("90 of 100");
  });

  it("writes the dates with the shared range, including a single day", () => {
    mocks.data.list = {
      items: [
        edition("multi"),
        edition("one", {
          startDate: "2099-12-17T14:00:00Z",
          endDate: "2099-12-17T22:00:00Z",
        }),
      ],
    };
    mount();
    expect(host.textContent).toContain("Dec 17 – 19, 2099");
    expect(host.textContent).toContain("Dec 17, 2099");
    expect(host.textContent).not.toContain("Dec 17 – 17");
  });

  it("keeps a registered edition that is no longer listed", () => {
    mocks.data.list = { items: [] };
    mocks.data.myRegistrations = {
      items: [
        {
          id: "r1",
          hackathonId: "old",
          registrationStatus: "checked_in",
          hackathon: edition("old", { status: "completed" }),
        },
      ],
    };
    mount();
    expect(actions("Open")[0]?.getAttribute("href")).toBe(
      "/hackathons/edition-old",
    );
    expect(host.textContent).toContain("Checked in");
  });

  it("shows My projects only once there is one", () => {
    mocks.data.list = { items: [edition("a")] };
    mount();
    const chip = () =>
      [...host.querySelectorAll("button")].find(
        (b) => b.textContent === "My projects",
      );
    expect(chip()).toBeUndefined();

    act(() => root.unmount());
    host.remove();
    mocks.data.myProjects = {
      items: [{ id: "p1", name: "Bloom", status: "submitted" }],
    };
    mount();
    expect(chip()).toBeDefined();
  });
});
