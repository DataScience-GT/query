// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import ClubPage from "../ClubPage";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const state = vi.hoisted(() => ({ isMember: false, eventsFail: false }));

vi.mock("next-auth/react", () => ({
  useSession: () => ({
    data: { user: { name: "Ada Lovelace" } },
    status: "authenticated",
  }),
}));
vi.mock("@/lib/use-login-redirect", () => ({ useLoginRedirect: () => {} }));
vi.mock("@/lib/use-invalidate-membership", () => ({
  useInvalidateMembership: () => () => {},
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
vi.mock("../CheckInPanel", () => ({ CheckInPanel: () => null }));
vi.mock("../EventPanels", () => ({
  UpNextPanel: () => null,
  UpcomingPanel: () => null,
  RecentCheckInsPanel: () => null,
}));
vi.mock("@connectrpc/connect-query", () => ({
  useQuery: (method: { localName: string }) => ({
    data: {
      checkStatus: { isMember: state.isMember },
      myProgress: { enrolled: false, term: "2026-fall", sessions: [] },
    }[method.localName],
    isPending: false,
    isError: method.localName === "list" && state.eventsFail,
  }),
  useMutation: () => ({ error: null, isPending: false, mutate: () => {} }),
}));

let root: Root;
let host: HTMLDivElement;

const render = () => act(() => root.render(<ClubPage />));
const status = () => host.querySelector('[role="status"]');

beforeEach(() => {
  state.isMember = false;
  state.eventsFail = false;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("ClubPage", () => {
  it("names this semester's bootcamp on the join", () => {
    render();

    expect(host.textContent).toContain("Add the Fall 2026 bootcamp");
  });

  it("says the events did not load, not that there are none", () => {
    state.eventsFail = true;
    render();

    expect(host.textContent).toContain("Couldn't load events");
  });

  it("keeps the status line in place across a join, so it is announced", () => {
    render();
    const line = status();
    expect(line?.textContent).toBe("Not a member");

    state.isMember = true;
    render();

    expect(status()).toBe(line);
    expect(line?.textContent).toBe("MemberActive");
  });
});
