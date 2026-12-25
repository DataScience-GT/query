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
vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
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
    useQuery: (
      method: { localName: string },
      _input?: unknown,
      options?: { enabled?: boolean },
    ) => ({
      data: read(method.localName),
      // As react-query has it: a disabled query stays pending.
      isPending: options?.enabled === false,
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

    expect(button("Leave bootcamp")).toBeUndefined();
    await click("Join bootcamp");

    expect(state.calls).toEqual([["setEnrolled", { enrolled: true }]]);
    expect(state.invalidate).toHaveBeenCalledTimes(1);
  });

  it("shows why adding it was refused", async () => {
    state.refusal = new ConnectError(
      "Join the club first. It is free.",
      Code.PermissionDenied,
    );
    render();

    await click("Join bootcamp");

    expect(host.querySelector('[role="alert"]')?.textContent).toBe(
      "Join the club first. It is free.",
    );
    expect(state.invalidate).not.toHaveBeenCalled();
  });

  it("sends somebody who is not a member to join first", () => {
    state.isMember = false;
    render();

    expect(button("Join bootcamp")).toBeUndefined();
    expect(host.querySelector('a[href="/club#membership"]')?.textContent).toBe(
      "Join the club",
    );
  });

  it("can still be added when every posted session is in the past", () => {
    state.posted = [
      { id: "s1", title: "Week 1", eventDate: new Date("2020-09-01") },
    ];
    render();

    expect(button("Join bootcamp")).toBeDefined();
  });

  it("shows when each posted week meets, with nothing to download", () => {
    state.posted = [
      {
        id: "s1",
        title: "Bootcamp week 1: Pandas",
        eventDate: new Date("2026-09-14T22:00:00Z"),
      },
    ];
    render();

    const week = host.querySelector(
      'ol[aria-label="Fall 2026 bootcamp weeks"] li',
    );
    expect(week?.textContent).toContain("Pandas");
    expect(week?.textContent).toContain("Mon, Sep 14, 6:00 PM");
    expect(week?.querySelector("dl")).toBeNull();
  });
});

describe("BootcampPage once the bootcamp is added", () => {
  beforeEach(() => {
    state.enrolled = true;
  });

  it("removes it only after a confirm dialog", async () => {
    render();

    await click("Leave bootcamp");

    expect(dialog()?.textContent).toContain("Leave the Fall 2026 bootcamp?");
    expect(dialog()?.textContent).toContain("attendance is kept");
    expect(state.calls).toEqual([]);

    await click("Leave");

    expect(dialog()).toBeNull();
    expect(state.calls).toEqual([["setEnrolled", { enrolled: false }]]);
    expect(state.invalidate).toHaveBeenCalledTimes(1);
  });

  it("leaves it alone when cancelled, and gives focus back", async () => {
    render();

    await click("Leave bootcamp");
    await click("Cancel");

    expect(dialog()).toBeNull();
    expect(document.activeElement).toBe(button("Leave bootcamp"));
    expect(state.calls).toEqual([]);
  });

  it("shows why removing it failed", async () => {
    state.refusal = new ConnectError("Try again.", Code.Unavailable);
    render();

    await click("Leave bootcamp");
    await click("Leave");

    expect(host.querySelector('[role="alert"]')?.textContent).toBe(
      "Try again.",
    );
  });

  it("can be removed between sessions, when no later date is posted yet", () => {
    state.sessions = [{ id: "s1", title: "Week 1", past: true }];
    render();

    expect(button("Leave bootcamp")).toBeDefined();
  });
});

// The eight fall weeks as a spring member gets them: week 1 opens January 5,
// 2027 at midnight in Atlanta, then one more every seven days. The server
// publishes only the ones that have opened.
const springWeeks = (open: number) =>
  Array.from({ length: 8 }, (_, i) => ({
    id: `w${i + 1}`,
    term: "2026-fall",
    week: i + 1,
    title: `Topic ${i + 1}`,
    opensAt: timestampFromDate(new Date(Date.UTC(2027, 0, 5 + 7 * i, 5))),
    isPublished: i < open,
  }));

describe("BootcampPage in spring", () => {
  beforeEach(() => {
    state.term = "2027-spring";
  });

  it("shows how far the recordings have opened, with no room or attendance", async () => {
    state.enrolled = true;
    state.workshops = springWeeks(3);
    render();

    expect(host.textContent).toContain("3 of 8 open");
    expect(host.textContent).toContain("Opens January 26");
    expect(host.textContent).not.toContain("Room");
    expect(host.textContent).not.toContain("Attended");
    expect(host.textContent).not.toContain("To be announced");

    await click("Leave bootcamp");

    expect(dialog()?.textContent).toContain("Its materials are hidden.");
    expect(host.textContent).not.toContain("attendance");
    await click("Cancel");
  });

  it("can still be removed when a session filed under the spring is past", () => {
    state.enrolled = true;
    state.sessions = [{ id: "s1", title: "Week 1", past: true }];
    render();

    expect(button("Leave bootcamp")).toBeDefined();
  });

  it("names no next week once every week is open", () => {
    state.enrolled = true;
    state.workshops = springWeeks(8);
    render();

    expect(host.textContent).toContain("8 of 8 open");
    expect(host.textContent).not.toContain("Opens");
  });

  it("offers the fall recordings to a member who has not added it", async () => {
    render();

    expect(host.textContent).toContain(
      "Fall 2026 recordings and notebooks, one week opening every week. Free.",
    );
    expect(host.textContent).not.toContain("No dates yet");
    await click("Join bootcamp");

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
    expect(button("Join bootcamp")).toBeUndefined();
    expect(host.textContent).toContain("Fall 2026 materials");
  });
});
