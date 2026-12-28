// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import InitiativesPage from "../InitiativesPage";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const state = vi.hoisted(() => ({
  applications: [] as object[],
  isActive: true,
  applicationsFail: false,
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
vi.mock("@/lib/use-portal-context", () => ({
  usePortalContext: () => ({ data: undefined }),
}));
vi.mock("@tanstack/react-query", () => ({
  useQueryClient: () => ({ invalidateQueries: vi.fn() }),
}));
vi.mock("@connectrpc/connect-query", () => {
  const read = (name: string) =>
    ({
      list: {
        items: [{ id: "open1", title: "Robot Arm", accepted: 0 }],
        term: "",
        open: true,
      },
      myApplications: { items: state.applications },
      checkStatus: { isActive: state.isActive },
      myProposals: { items: [] },
    })[name];
  return {
    createConnectQueryKey: () => [],
    useQuery: (method: { localName: string }) => {
      const failed =
        state.applicationsFail && method.localName === "myApplications";
      return {
        data: failed ? undefined : read(method.localName),
        isPending: false,
        isSuccess: !failed,
        error: failed ? new Error("go down") : null,
      };
    },
    useMutation: () => ({
      mutate: vi.fn(),
      reset: vi.fn(),
      isPending: false,
      error: null,
    }),
  };
});

let root: Root;
let host: HTMLDivElement;

const own = (n: number, more: object = {}) => ({
  id: `own${n}`,
  title: `Own ${n}`,
  myStatus: "accepted",
  ...more,
});
const render = () => act(() => root.render(<InitiativesPage />));
const applyButtons = () =>
  [...host.querySelectorAll("button")].filter(
    (button) => button.textContent === "Apply",
  );

beforeEach(() => {
  state.applications = [];
  state.isActive = true;
  state.applicationsFail = false;
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("InitiativesPage", () => {
  it("offers no third project", () => {
    state.applications = [own(1), own(2, { myStatus: "pending" })];
    render();

    expect(applyButtons()).toHaveLength(0);
    expect(host.textContent).toContain("2 of 2 projects");
  });

  it("counts neither an archived project nor a rejected one", () => {
    state.applications = [
      own(1),
      own(2, { archivedAt: { seconds: 0n, nanos: 0 } }),
      own(3, { myStatus: "rejected" }),
    ];
    render();

    expect(applyButtons()).toHaveLength(1);
    expect(host.textContent).toContain("1 of 2 projects");
  });

  it("shows an unanswered application to an archived project as closed", () => {
    state.applications = [
      own(1, {
        myStatus: "pending",
        archivedAt: { seconds: 0n, nanos: 0 },
      }),
    ];
    render();

    expect(host.textContent).toContain("Closed");
    expect(host.textContent).not.toContain("Pending");
  });

  it("offers nothing to apply to while their applications are unknown", () => {
    state.applicationsFail = true;
    render();

    expect(applyButtons()).toHaveLength(0);
    expect(host.textContent).not.toContain("of 2 projects");
  });

  it("sends somebody who is not a member to join first", () => {
    state.isActive = false;
    render();

    expect(applyButtons()).toHaveLength(0);
    expect(host.querySelector('a[href="/club#membership"]')?.textContent).toBe(
      "Join the club",
    );
  });
});
