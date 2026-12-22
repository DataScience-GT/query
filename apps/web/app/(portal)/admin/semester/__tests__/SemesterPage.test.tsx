// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { Code, ConnectError } from "@connectrpc/connect";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import SemesterPage from "../SemesterPage";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const state = vi.hoisted(() => ({
  // What each read answers, by method name.
  reads: {} as Record<string, unknown>,
  loadError: null as unknown,
  readOnly: false,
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
    className,
  }: {
    href: string;
    children: React.ReactNode;
    className?: string;
  }) => (
    <a href={href} className={className}>
      {children}
    </a>
  ),
}));
vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => state.readOnly,
}));
vi.mock("@tanstack/react-query", () => ({
  useQueryClient: () => ({ invalidateQueries: state.invalidate }),
}));
vi.mock("@connectrpc/connect-query", async () => {
  const { useState } = await import("react");
  return {
    createConnectQueryKey: () => ["key"],
    useQuery: (method: { localName: string }) => ({
      data: state.reads[method.localName],
      isPending: false,
      error: method.localName === "get" ? state.loadError : null,
    }),
    useMutation: (
      method: { localName: string },
      options: { onSuccess: () => void },
    ) => {
      const [error, setError] = useState<unknown>(null);
      const [data, setData] = useState<unknown>(undefined);
      return {
        error,
        data,
        isPending: false,
        mutate: (input: unknown) => {
          state.calls.push([method.localName, input]);
          if (state.refusal) {
            setError(state.refusal);
            return;
          }
          setData({ copied: 9, fromTerm: "2026-fall" });
          options.onSuccess();
        },
      };
    },
  };
});

const semester = (term: string, starts: string, more: object = {}) => ({
  term,
  startsAt: timestampFromDate(new Date(starts)),
  workshops: 0,
  workshopsPublished: 0,
  sessionsDated: 0,
  recordings: 0,
  materialTerm: term,
  ...more,
});
const fall2026 = () =>
  semester("2026-fall", "2026-07-25T04:00:00Z", { workshops: 9 });
const spring2027 = (more: object = {}) =>
  semester("2027-spring", "2027-01-05T05:00:00Z", {
    materialTerm: "2026-fall",
    ...more,
  });
const fall2027 = (more: object = {}) =>
  semester("2027-fall", "2027-07-25T04:00:00Z", more);

/** Late in spring 2027, so the checklist is for the fall after it. */
const beforeFall2027 = (more: object = {}) => {
  vi.setSystemTime(new Date("2027-05-01T16:00:00Z"));
  state.reads.get = {
    current: spring2027(),
    next: fall2027({ copyFrom: "2026-fall", ...more }),
  };
};

let root: Root;
let host: HTMLDivElement;

const render = () => act(() => root.render(<SemesterPage />));
const button = () => host.querySelector("button");
const click = () => act(async () => button()?.click());
const heading = () => host.querySelector("h2")?.textContent;
const step = (title: string) =>
  [...host.querySelectorAll("li")].find(
    (item) => item.querySelector("h3")?.textContent === title,
  );

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2026-12-22T17:00:00Z"));
  state.reads = {
    get: {
      current: fall2026(),
      next: spring2027(),
    },
    adminWorkshops: { items: Array.from({ length: 9 }, () => ({})) },
    adminList: { items: [] },
    listProposals: { items: [] },
  };
  state.loadError = null;
  state.readOnly = false;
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
  vi.useRealTimers();
});

describe("SemesterPage", () => {
  it("says what is running and that the next one starts by itself", () => {
    render();

    expect(host.textContent).toContain("Fall 2026, since Jul 25, 2026");
    expect(host.textContent).toContain(
      "Spring 2027 starts by itself on January 5, 2027",
    );
    expect(host.textContent).toContain("Memberships never reset");
    expect(heading()).toBe("Get Spring 2027 ready");
  });

  it("asks only for the recordings before a spring", () => {
    state.reads.get = {
      current: fall2026(),
      next: spring2027({
        workshops: 9,
        workshopsPublished: 9,
        recordings: 7,
      }),
    };
    render();

    expect(step("Recordings")?.textContent).toContain(
      "To do7 of 9 fall weeks have a recording",
    );
    expect(step("Materials published")?.textContent).toContain(
      "Done9 of 9 published",
    );
    for (const title of ["Recordings", "Materials published"]) {
      expect(step(title)?.querySelector("a")?.getAttribute("href")).toBe(
        "/admin/bootcamp?term=2026-fall",
      );
    }
    expect(step("Bootcamp weeks")).toBeUndefined();
    expect(step("Session dates")).toBeUndefined();
    expect(button()).toBeNull();
    expect(host.textContent).toContain(
      "From January 5, 2027 a week opens every week by itself.",
    );
  });

  it("counts recordings against the weeks published so far", () => {
    state.reads.get = {
      current: fall2026(),
      next: spring2027({
        workshops: 9,
        workshopsPublished: 5,
        recordings: 5,
      }),
    };
    render();

    expect(step("Recordings")?.textContent).toContain(
      "Done5 of 5 published fall weeks have a recording",
    );
    expect(step("Materials published")?.textContent).toContain(
      "To do5 of 9 published",
    );
  });

  it("is not done while no fall week is published", () => {
    state.reads.get = {
      current: fall2026(),
      next: spring2027({ workshops: 9 }),
    };
    render();

    expect(step("Recordings")?.textContent).toContain(
      "To doNo fall week is published yet.",
    );
  });

  it("copies the last semester's weeks into the next fall", async () => {
    beforeFall2027();
    render();

    expect(button()?.textContent).toBe("Copy 9 weeks from Fall 2026");
    await click();

    expect(state.calls).toEqual([["copyBootcamp", { term: "2027-fall" }]]);
    expect(state.invalidate).toHaveBeenCalledTimes(3);
    const answer = host.querySelector('[role="status"]');
    expect(answer?.textContent).toBe(
      "Copied 9 weeks from Fall 2026 as drafts.",
    );
    expect(document.activeElement).toBe(answer);
  });

  it("shows why copying was refused", async () => {
    beforeFall2027();
    state.refusal = new ConnectError(
      "No earlier bootcamp to copy.",
      Code.FailedPrecondition,
    );
    render();

    await click();

    expect(host.querySelector('[role="alert"]')?.textContent).toBe(
      "No earlier bootcamp to copy.",
    );
    expect(state.invalidate).not.toHaveBeenCalled();
  });

  it("shows where each step stands once the weeks exist", () => {
    beforeFall2027({
      workshops: 9,
      sessionsDated: 9,
      workshopsPublished: 2,
    });
    state.reads.adminList = {
      items: [
        { isOpen: true },
        { isOpen: false },
        { isOpen: true, archivedAt: {} },
      ],
    };
    state.reads.listProposals = { items: [{}, {}] };
    render();

    expect(button()).toBeNull();
    expect(step("Bootcamp weeks")?.textContent).toContain("Done9 weeks");
    expect(step("Session dates")?.textContent).toContain("Done9 of 9 set");
    expect(step("Materials published")?.textContent).toContain(
      "To do2 of 9 published",
    );
    expect(step("Subteams open")?.textContent).toContain(
      "Done1 open to applications",
    );
    expect(step("Club projects reviewed")?.textContent).toContain(
      "To do2 waiting for an answer",
    );
    expect(
      step("Session dates")?.querySelector("a")?.getAttribute("href"),
    ).toBe("/admin/bootcamp?term=2027-fall");
    expect(
      step("Officers and roles")?.querySelector("a")?.getAttribute("href"),
    ).toBe("/admin/staff");
  });

  it("keeps the checklist on a new semester for its first 45 days", () => {
    state.reads.get = {
      current: spring2027(),
      next: fall2027(),
    };

    vi.setSystemTime(new Date("2027-02-18T17:00:00Z"));
    render();
    expect(heading()).toBe("Get Spring 2027 ready");

    act(() => root.unmount());
    root = createRoot(host);
    vi.setSystemTime(new Date("2027-02-19T17:00:00Z"));
    render();
    expect(heading()).toBe("Get Fall 2027 ready");
    // Nothing to copy from, so the page says where weeks are added.
    expect(step("Bootcamp weeks")?.textContent).toContain(
      "None yet. Add them on the Bootcamp page.",
    );
  });

  it("gives a read-only bug tester no copying and no staff link", () => {
    beforeFall2027();
    state.readOnly = true;
    render();

    expect(button()?.disabled).toBe(true);
    expect(button()?.title).toBe("Read-only");
    expect(step("Officers and roles")?.querySelector("a")).toBeNull();
  });

  it("says so when the semester does not load", () => {
    state.reads.get = undefined;
    state.loadError = new ConnectError(
      "Backend unavailable.",
      Code.Unavailable,
    );
    render();

    expect(host.querySelector('[role="alert"]')?.textContent).toBe(
      "The semester did not load. Backend unavailable. Reload the page to try again.",
    );
  });
});
