// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { PortalTabBar } from "../shell/PortalTabBar";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

vi.mock("next/navigation", () => ({ usePathname: () => "/dashboard" }));
vi.mock("next-auth/react", () => ({
  useSession: () => ({ data: { user: { name: "Ada" } } }),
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
vi.mock("../shell/AccountActions", () => ({
  SignOutButton: () => null,
  ThemeToggle: () => null,
}));
vi.mock("../shell/Brand", () => ({ Brand: () => null }));

let root: Root;
let host: HTMLDivElement;

// jsdom has no popover, so the event the browser fires is sent by hand.
const toggle = (newState: "open" | "closed") =>
  act(() => {
    host
      .querySelector("#portal-more")
      ?.dispatchEvent(Object.assign(new Event("toggle"), { newState }));
  });

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() => root.render(<PortalTabBar sections={[]} />));
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("PortalTabBar's More list", () => {
  it("takes focus when it opens and gives it back when it closes", () => {
    // jsdom focuses nothing inside a popover it cannot open, so this reads which
    // element was asked to take focus.
    const focus = vi.spyOn(HTMLElement.prototype, "focus");
    const heading = host.querySelector("#portal-more h2");
    const button = host.querySelector('button[popovertarget="portal-more"]');
    expect(heading?.textContent).toBe("More");

    toggle("open");
    expect(focus.mock.contexts).toEqual([heading]);

    toggle("closed");
    expect(focus.mock.contexts).toEqual([heading, button]);
    focus.mockRestore();
  });
});
