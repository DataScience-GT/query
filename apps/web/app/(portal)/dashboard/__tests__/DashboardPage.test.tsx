import type * as ConnectQuery from "@connectrpc/connect-query";
import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it, vi } from "vitest";

import Dashboard from "../DashboardPage";

Object.assign(globalThis, { React });

const state = vi.hoisted(() => ({
  portal: undefined as unknown,
  registrations: undefined as { items: unknown[] } | undefined,
  loadingEditions: false,
  registrationsFail: false,
  editionsFail: false,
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
    isLoading: method.localName === "list" && state.loadingEditions,
    isError:
      (method.localName === "myRegistrations" && state.registrationsFail) ||
      (method.localName === "list" && state.editionsFail),
  }),
}));
vi.mock("../ClubHome", () => ({
  ClubHome: ({ alone }: { alone: boolean }) => (
    <p>{alone ? "club alone" : "club under"}</p>
  ),
}));
vi.mock("../HackathonHome", () => ({
  offeredEditions: () => [],
  HackathonHome: ({ alone }: { alone: boolean }) => (
    <p>{alone ? "hackathon alone" : "hackathon over"}</p>
  ),
}));
vi.mock("../JoinHome", () => ({
  JoinHome: ({ loading }: { loading?: boolean }) => (
    <p>{loading ? "join page loading" : "join page"}</p>
  ),
}));

const nonMember = { member: { isMember: false, hasLapsed: false } };
const member = { member: { isMember: true, hasLapsed: false } };
const registered = { items: [{ id: "r1" }] };
const home = () => renderToStaticMarkup(<Dashboard />);

beforeEach(() => {
  state.portal = nonMember;
  state.registrations = { items: [] };
  state.loadingEditions = false;
  state.registrationsFail = false;
  state.editionsFail = false;
});

describe("which Home", () => {
  it("shows the two ways to join to somebody with neither side", () => {
    expect(home()).toContain("join page");
  });

  it("tells the join page while the edition list is still loading", () => {
    state.loadingEditions = true;
    expect(home()).toContain("join page loading");
  });

  it("shows the club alone to a member or a lapsed one", () => {
    state.portal = member;
    expect(home()).toContain("club alone");

    state.portal = { member: { isMember: false, hasLapsed: true } };
    expect(home()).toContain("club alone");
  });

  it("shows the hackathon alone to a registered non-member", () => {
    state.registrations = registered;
    expect(home()).toContain("hackathon alone");
    expect(home()).not.toContain("club");
  });

  it("puts the hackathon over the club for someone on both sides", () => {
    state.portal = member;
    state.registrations = registered;
    expect(home()).toContain("<p>hackathon over</p><p>club under</p>");
  });

  it("offers a retry when the registrations could not be read", () => {
    state.registrations = undefined;
    state.registrationsFail = true;
    expect(home()).toContain("Try again");
    expect(home()).not.toContain("hackathon alone");
  });

  it("keeps the club half when a member's registrations fail", () => {
    state.portal = member;
    state.registrations = undefined;
    state.registrationsFail = true;
    expect(home()).toContain("Try again");
    expect(home()).toContain("club under");
  });

  it("shows the club when only the edition list fails", () => {
    state.portal = member;
    state.editionsFail = true;
    expect(home()).toContain("club alone");
    expect(home()).not.toContain("Try again");
  });

  it("takes no side away when a read is missing", () => {
    state.registrations = undefined;
    expect(home()).toContain("hackathon alone");

    state.registrations = { items: [] };
    state.portal = undefined;
    expect(home()).toContain("club under");
  });
});
