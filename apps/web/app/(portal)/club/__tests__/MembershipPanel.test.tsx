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
}));

vi.mock("@/lib/use-invalidate-membership", () => ({
  useInvalidateMembership: () => state.invalidate,
}));
vi.mock("@connectrpc/connect-query", async () => {
  const { useState } = await import("react");
  return {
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
  bootcampAdded = false,
) =>
  act(() =>
    root.render(
      <MembershipPanel state={membership} bootcampAdded={bootcampAdded} />,
    ),
  );
const buttons = () => [...host.querySelectorAll("button")];
const checkbox = () =>
  host.querySelector<HTMLInputElement>('input[type="checkbox"]');
const click = (element: HTMLElement | null | undefined) =>
  act(() => element?.click());

beforeEach(() => {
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

    click(checkbox());
    click(buttons()[0]);

    expect(state.calls).toEqual([["join", { bootcamp: true }]]);
  });

  it("lets a lapsed member renew", () => {
    render(LAPSED);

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

  it("offers a renewal in the last 30 days, and no bootcamp already added", () => {
    render({ ...MEMBER, daysRemaining: 30 }, true);

    expect(buttons().map((b) => b.textContent)).toEqual(["Renew for free"]);
    expect(checkbox()).toBeNull();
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
