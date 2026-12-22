import type * as ConnectQuery from "@connectrpc/connect-query";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it, vi } from "vitest";

import Dashboard from "../DashboardPage";

Object.assign(globalThis, { React });

const state = vi.hoisted(() => ({
  portal: undefined as unknown,
  registrations: undefined as { items: unknown[] } | undefined,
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
vi.mock("next-auth/react", () => ({
  useSession: () => ({
    data: { user: { id: "u1" } },
    status: "authenticated",
  }),
}));
vi.mock("@/lib/use-portal-context", () => ({
  usePortalContext: () => ({ data: state.portal }),
}));
vi.mock("@/lib/use-next-step", () => ({
  useNextStep: () => ({ step: null, loading: false }),
}));
vi.mock("@/lib/use-login-redirect", () => ({ useLoginRedirect: () => {} }));
vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<typeof ConnectQuery>()),
  useQuery: (method: { localName: string }) => ({
    data:
      method.localName === "myRegistrations" ? state.registrations : undefined,
    isLoading: false,
  }),
}));

const nonMember = { member: { isMember: false, hasLapsed: false } };
const NEWCOMER = "Join the club, a hackathon or both.";
const USUAL = "Your hackathon and club activity, kept separate.";
const home = () => renderToStaticMarkup(<Dashboard />);

beforeEach(() => {
  state.portal = nonMember;
  state.registrations = { items: [] };
});

describe("Home header line", () => {
  it("tells somebody with neither side what they can join", () => {
    expect(home()).toContain(NEWCOMER);
    expect(home()).toContain("Each one appears in the menu once you do.");
  });

  it("keeps the usual line for a member or a registered hacker", () => {
    state.portal = { member: { isMember: true, hasLapsed: false } };
    expect(home()).toContain(USUAL);

    state.portal = nonMember;
    state.registrations = { items: [{ id: "r1" }] };
    expect(home()).toContain(USUAL);
  });

  it("keeps the usual line when either read is missing", () => {
    state.registrations = undefined;
    expect(home()).toContain(USUAL);

    state.registrations = { items: [] };
    state.portal = undefined;
    expect(home()).toContain(USUAL);
  });
});
