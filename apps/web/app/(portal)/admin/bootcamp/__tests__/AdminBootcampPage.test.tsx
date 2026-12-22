// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import AdminBootcampPage from "../AdminBootcampPage";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

vi.mock("next-auth/react", () => ({
  useSession: () => ({ data: { user: {} }, status: "authenticated" }),
}));
vi.mock("next/dynamic", () => ({ default: () => () => null }));
vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
}));
vi.mock("@/components/portal/EventQR", () => ({
  useEventQR: () => ({ modal: null, show: vi.fn(), generatingFor: null }),
}));
vi.mock("@/components/portal/BootcampMaterialsTable", () => ({
  BootcampMaterialsTable: () => <table />,
}));
vi.mock("@tanstack/react-query", () => ({
  useQueryClient: () => ({ invalidateQueries: vi.fn() }),
}));
const failing = vi.hoisted(() => ({ semester: false }));
// Fall 2026 is running and spring 2027 is next.
vi.mock("@connectrpc/connect-query", () => ({
  createConnectQueryKey: () => ["key"],
  useQuery: (method: { localName: string }, input?: { term?: string }) => {
    const term = input?.term ?? "2026-fall";
    const data = {
      attendance: {
        term,
        terms: ["2027-spring", "2026-fall"],
        sessions: [],
        members: term === "2027-spring" ? [springMember] : [],
      },
      adminWorkshops: { items: [] },
      get: {
        current: { term: "2026-fall", materialTerm: "2026-fall" },
        next: { term: "2027-spring", materialTerm: "2026-fall" },
      },
    }[method.localName];
    return failing.semester && method.localName === "get"
      ? { data: undefined, isPending: false, error: new Error("offline") }
      : { data, isPending: false, error: null };
  },
  useMutation: () => ({
    mutate: vi.fn(),
    mutateAsync: vi.fn(),
    isPending: false,
  }),
}));

const springMember = {
  userId: "u1",
  name: "Ada Lovelace",
  email: "ada@gatech.edu",
  attendedEventIds: [],
  attendedCount: 0,
};

let root: Root;
let host: HTMLDivElement;

const render = (term: string) =>
  act(() => root.render(<AdminBootcampPage initialTerm={term} />));
const button = (name: string) =>
  [...host.querySelectorAll("button")].find(
    (candidate) => candidate.textContent === name,
  );

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("AdminBootcampPage", () => {
  it("points a spring at the fall it replays and still lists who is in it", () => {
    render("2027-spring");

    expect(host.textContent).toContain(
      "Spring uses the recordings of Fall 2026.",
    );
    expect(button("Add workshop")).toBeUndefined();
    expect(host.textContent).toContain("Ada Lovelace");
    expect(host.textContent).toContain("ada@gatech.edu");
    expect(host.textContent).not.toContain("Session check-in");

    act(() => button("Open Fall 2026")?.click());

    expect(document.activeElement?.textContent).toBe("Workshop materials");
    expect(button("Add workshop")).toBeDefined();
    expect(host.textContent).toContain("Session check-in");
  });

  it("says so when the semester did not load, instead of guessing the controls", () => {
    failing.semester = true;
    render("2027-spring");
    failing.semester = false;

    expect(host.textContent).toContain("The bootcamp did not load");
    expect(host.textContent).not.toContain("Add workshop");
  });

  it("adds weeks to a fall as before", () => {
    render("2026-fall");

    expect(button("Add workshop")).toBeDefined();
    expect(host.textContent).not.toContain("Spring uses the recordings");
  });
});
