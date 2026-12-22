// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { ConfirmHost } from "@query/ui/ConfirmDialog";

import BootcampPage from "../BootcampPage";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const state = vi.hoisted(() => ({
  term: "2026-fall",
  enrolled: false,
  isMember: true,
  posted: [] as { id: string; title: string; eventDate: Date }[],
  workshops: [] as object[],
  // The enrolled member's sessions.
  sessions: [] as { id: string; title: string; past: boolean }[],
  // Every write made, as [method, input].
  calls: [] as [string, unknown][],
  // What the next write is refused with, when a test wants one to fail.
  refusal: null as unknown,
  invalidate: vi.fn(),
}));

vi.mock("next-auth/react", () => ({
  useSession: () => ({ data: { user: {} }, status: "authenticated" }),
}));
vi.mock("next/link", () => ({
  default: ({
    href,
    children,
  }: {
    href: string;
    children: React.ReactNode;
  }) => <a href={href}>{children}</a>,
}));
vi.mock("@/lib/use-login-redirect", () => ({ useLoginRedirect: () => {} }));
vi.mock("@/lib/use-invalidate-membership", () => ({
  useInvalidateMembership: () => state.invalidate,
}));
vi.mock("@/components/portal/BootcampMaterialsTable", () => ({
  BootcampMaterialsTable: () => <table />,
}));
vi.mock("@connectrpc/connect-query", async () => {
  const { useState } = await import("react");
  const read = (name: string) =>
    ({
      myProgress: {
        enrolled: state.enrolled,
        term: state.term,
        sessions: state.sessions,
        attended: 0,
        held: 0,
      },
      workshops: { items: state.workshops },
      checkStatus: { isMember: state.isMember },
      bootcampSessions: { items: state.posted },
    })[name];
  return {
    useQuery: (method: { localName: string }) => ({
      data: read(method.localName),
      isPending: false,
      error: null,
    }),
    useMutation: (
      method: { localName: string },
      options: { onSuccess: () => void },
    ) => {
      const [error, setError] = useState<unknown>(null);
      return {
        error,
        isPending: false,
        mutate: (input: unknown) => {
          state.calls.push([method.localName, input]);
          if (state.refusal) setError(state.refusal);
          else options.onSuccess();
        },
      };
    },
  };
});

let root: Root;
let host: HTMLDivElement;

const render = () =>
  act(() =>
    root.render(
      <>
        <BootcampPage />
        <ConfirmHost />
      </>,
    ),
  );
const button = (name: string) =>
  [...host.querySelectorAll("button")].find(
    (candidate) => candidate.textContent === name,
  );
// A real click focuses the button it lands on; `click()` alone does not.
const click = (name: string) =>
  act(async () => {
    button(name)?.focus();
    button(name)?.click();
  });
const dialog = () => host.querySelector('[role="dialog"]');

beforeEach(() => {
  state.term = "2026-fall";
  state.enrolled = false;
  state.isMember = true;
  state.posted = [];
  state.workshops = [];
  state.sessions = [];
  state.calls = [];
  state.refusal = null;
  state.invalidate.mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("BootcampPage before the bootcamp is added", () => {
  it("lets a member add it", async () => {
    render();

    expect(button("Remove bootcamp")).toBeUndefined();
    await click("Add the bootcamp");

    expect(state.calls).toEqual([["setEnrolled", { enrolled: true }]]);
    expect(state.invalidate).toHaveBeenCalledTimes(1);
  });

  it("shows why adding it was refused", async () => {
    state.refusal = new ConnectError(
      "Join the club first. It is free.",
      Code.PermissionDenied,
    );
    render();

    await click("Add the bootcamp");

    expect(host.querySelector('[role="alert"]')?.textContent).toBe(
      "Join the club first. It is free.",
    );
    expect(state.invalidate).not.toHaveBeenCalled();
  });

  it("sends somebody who is not a member to join first", () => {
    state.isMember = false;
    render();

    expect(button("Add the bootcamp")).toBeUndefined();
    expect(host.querySelector('a[href="/club#membership"]')?.textContent).toBe(
      "Join the club, it is free",
    );
  });

  it("says a term with every session behind it has ended", () => {
    state.posted = [
      { id: "s1", title: "Week 1", eventDate: new Date("2020-09-01") },
    ];
    render();

    expect(host.textContent).toContain("The Fall 2026 bootcamp has ended");
    expect(button("Add the bootcamp")).toBeUndefined();
  });
});

describe("BootcampPage once the bootcamp is added", () => {
  beforeEach(() => {
    state.enrolled = true;
  });

  it("removes it only after a confirm dialog", async () => {
    render();

    await click("Remove bootcamp");

    expect(dialog()?.textContent).toContain("Remove the Fall 2026 bootcamp?");
    expect(dialog()?.textContent).toContain("attendance is kept");
    expect(state.calls).toEqual([]);

    await click("Yes, remove it");

    expect(dialog()).toBeNull();
    expect(state.calls).toEqual([["setEnrolled", { enrolled: false }]]);
    expect(state.invalidate).toHaveBeenCalledTimes(1);
  });

  it("leaves it alone when cancelled, and gives focus back", async () => {
    render();

    await click("Remove bootcamp");
    await click("Cancel");

    expect(dialog()).toBeNull();
    expect(document.activeElement).toBe(button("Remove bootcamp"));
    expect(state.calls).toEqual([]);
  });

  it("shows why removing it failed", async () => {
    state.refusal = new ConnectError("Try again.", Code.Unavailable);
    render();

    await click("Remove bootcamp");
    await click("Yes, remove it");

    expect(host.querySelector('[role="alert"]')?.textContent).toBe(
      "Try again.",
    );
  });

  it("can be removed while a session is still to come", () => {
    state.sessions = [
      { id: "s1", title: "Week 1", past: true },
      { id: "s2", title: "Week 2", past: false },
    ];
    render();

    expect(button("Remove bootcamp")).toBeDefined();
  });

  it("cannot be removed once every session is behind us", () => {
    state.sessions = [{ id: "s1", title: "Week 1", past: true }];
    render();

    expect(button("Remove bootcamp")).toBeUndefined();
  });
});

// The nine fall weeks as a spring member gets them: week 1 opens January 5,
// 2027 at midnight in Atlanta, then one more every seven days.
const springWeeks = () =>
  Array.from({ length: 9 }, (_, i) => ({
    id: `w${i + 1}`,
    term: "2026-fall",
    week: i + 1,
    title: `Topic ${i + 1}`,
    opensAt: timestampFromDate(new Date(Date.UTC(2027, 0, 5 + 7 * i, 5))),
  }));

describe("BootcampPage in spring", () => {
  beforeEach(() => {
    vi.useFakeTimers({ toFake: ["Date"] });
    vi.setSystemTime(new Date("2027-01-20T17:00:00Z"));
    state.term = "2027-spring";
  });
  afterEach(() => {
    vi.useRealTimers();
  });

  it("shows how far the recordings have opened, with no room or attendance", async () => {
    state.enrolled = true;
    state.workshops = springWeeks();
    render();

    expect(host.textContent).toContain("3 of 9 weeks open");
    expect(host.textContent).toContain("Week 4, January 26");
    expect(host.textContent).not.toContain("Room");
    expect(host.textContent).not.toContain("Attended");
    expect(host.textContent).not.toContain("To be announced");

    await click("Remove bootcamp");

    expect(dialog()?.textContent).toContain("Its materials are hidden.");
    expect(host.textContent).not.toContain("attendance");
    await click("Cancel");
  });

  it("can still be removed when a session filed under the spring is past", () => {
    state.enrolled = true;
    state.sessions = [{ id: "s1", title: "Week 1", past: true }];
    render();

    expect(button("Remove bootcamp")).toBeDefined();
  });

  it("names no next week once every week is open", () => {
    vi.setSystemTime(new Date("2027-03-02T17:00:00Z"));
    state.enrolled = true;
    state.workshops = springWeeks();
    render();

    expect(host.textContent).toContain("9 of 9 weeks open");
    expect(host.textContent).not.toContain("Opens next");
  });

  it("offers the fall recordings to a member who has not added it", async () => {
    render();

    expect(host.textContent).toContain(
      "These are the recordings and notebooks of the Fall 2026 bootcamp, with one week opening every week. It is free and optional.",
    );
    expect(host.textContent).not.toContain("not posted");
    await click("Add the bootcamp");

    expect(state.calls).toEqual([["setEnrolled", { enrolled: true }]]);
  });

  it("has nothing to add for somebody who holds that fall", () => {
    state.workshops = [
      { id: "w1", term: "2026-fall", week: 1, title: "Topic 1" },
    ];
    render();

    expect(host.textContent).toContain(
      "You already have every Fall 2026 week.",
    );
    expect(button("Add the bootcamp")).toBeUndefined();
    expect(host.textContent).toContain("Weekly materials");
  });
});
