// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { Code, ConnectError } from "@connectrpc/connect";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { MembershipPanel } from "../MembershipPanel";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const state = vi.hoisted(() => ({
  // Every call made, as [method, input].
  calls: [] as [string, unknown][],
  // What the next call is refused with, when a test wants one to fail.
  refusal: null as unknown,
  invalidate: vi.fn(),
  sessionName: "Ada Lovelace" as string | null,
  member: { firstName: "Member", lastName: "Member" },
}));

vi.mock("next-auth/react", () => ({
  useSession: () => ({ data: { user: { name: state.sessionName } } }),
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

vi.mock("@/lib/use-invalidate-membership", () => ({
  useInvalidateMembership: () => state.invalidate,
}));
vi.mock("@connectrpc/connect-query", async () => {
  const { useState } = await import("react");
  return {
    useQuery: (
      _method: unknown,
      _input: unknown,
      options: { enabled: boolean },
    ) => ({
      data: options.enabled ? { member: state.member } : undefined,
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

const NEVER_JOINED = { isMember: false, hasLapsed: false };
const LAPSED = { isMember: false, hasLapsed: true };
const MEMBER = { isMember: true, hasLapsed: false, daysRemaining: 200 };

let root: Root;
let host: HTMLDivElement;

const render = (
  membership: React.ComponentProps<typeof MembershipPanel>["state"],
  { bootcampTerm }: { bootcampTerm?: string } = { bootcampTerm: "2026-fall" },
) =>
  act(() =>
    root.render(
      <MembershipPanel state={membership} bootcampTerm={bootcampTerm} />,
    ),
  );
const reminder = () =>
  host.querySelector('a[href="/settings?tab=membership"]')?.textContent;
const buttons = () => [...host.querySelectorAll("button")];
const checkbox = () =>
  host.querySelector<HTMLInputElement>('input[type="checkbox"]');
const click = (element: HTMLElement | null | undefined) =>
  act(() => element?.click());

beforeEach(() => {
  state.calls = [];
  state.refusal = null;
  state.invalidate.mockClear();
  state.sessionName = "Ada Lovelace";
  state.member = { firstName: "Member", lastName: "Member" };
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("MembershipPanel", () => {
  it("lets somebody who never joined do it with one button, for free", () => {
    render(NEVER_JOINED);

    expect(host.textContent).toContain("Not a member");
    expect(host.textContent).toContain("Free for everyone");
    expect(buttons().map((b) => b.textContent)).toEqual(["Join the club"]);
    expect(checkbox()?.checked).toBe(false);

    click(buttons()[0]);

    expect(state.calls).toEqual([["join", { bootcamp: false }]]);
    expect(state.invalidate).toHaveBeenCalledTimes(1);
  });

  it("adds the bootcamp with the join when the box is ticked", () => {
    render(NEVER_JOINED);

    expect(host.textContent).toContain("Add the Fall 2026 bootcamp");
    click(checkbox());
    click(buttons()[0]);

    expect(state.calls).toEqual([["join", { bootcamp: true }]]);
  });

  it("offers the fall's recordings when the semester is a spring", () => {
    render(NEVER_JOINED, { bootcampTerm: "2027-spring" });

    expect(host.textContent).toContain("Add the Fall 2026 bootcamp recordings");
    expect(host.textContent).toContain(
      "One week opens every week. Free and optional.",
    );
    click(checkbox());
    click(buttons()[0]);

    expect(state.calls).toEqual([["join", { bootcamp: true }]]);
  });

  it("offers no bootcamp while the semester is unknown", () => {
    render(NEVER_JOINED, {});

    expect(checkbox()).toBeNull();
  });

  it("lets a lapsed member renew, without offering the bootcamp", () => {
    render(LAPSED);

    expect(checkbox()).toBeNull();

    expect(buttons().map((b) => b.textContent)).toEqual(["Renew for free"]);
    expect(host.textContent).not.toContain("Free for everyone");

    click(buttons()[0]);

    expect(state.calls).toEqual([["join", { bootcamp: false }]]);
  });

  it("offers no renewal while the term has more than 30 days left", () => {
    render(MEMBER);

    expect(buttons()).toEqual([]);
    expect(checkbox()).toBeNull();
  });

  it("offers a renewal in the last 30 days, without the bootcamp", () => {
    render({ ...MEMBER, daysRemaining: 30 });

    expect(buttons().map((b) => b.textContent)).toEqual(["Renew for free"]);
    expect(checkbox()).toBeNull();
  });

  it("asks a member with no name to add one", () => {
    state.sessionName = null;
    render(MEMBER);

    expect(reminder()).toBe("Add your name so officers can recognise you.");
  });

  it("asks once a first join by somebody with no name has gone through", () => {
    state.sessionName = null;
    render(NEVER_JOINED);
    expect(reminder()).toBeUndefined();

    render(MEMBER);

    expect(reminder()).toBeDefined();
  });

  it("stops asking once the member row has a name", () => {
    state.sessionName = null;
    state.member = { firstName: "Ada", lastName: "Lovelace" };
    render(MEMBER);

    expect(reminder()).toBeUndefined();
  });

  it("asks nothing of an account that has a name", () => {
    render(MEMBER);

    expect(reminder()).toBeUndefined();
  });

  it("shows why a join was refused", () => {
    state.refusal = new ConnectError(
      "An officer ended this membership. Contact an officer to rejoin.",
      Code.PermissionDenied,
    );
    render(LAPSED);

    click(buttons()[0]);

    expect(host.querySelector('[role="alert"]')?.textContent).toBe(
      "An officer ended this membership. Contact an officer to rejoin.",
    );
    expect(state.invalidate).not.toHaveBeenCalled();
  });
});
