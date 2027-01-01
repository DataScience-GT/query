// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

vi.mock("next/navigation", () => ({ usePathname: () => "/team" }));
vi.mock("next/image", () => ({ default: () => null }));
vi.mock("next/link", () => ({
  default: ({
    prefetch,
    ...props
  }: React.ComponentProps<"a"> & { prefetch?: boolean }) => (
    <a {...props} data-prefetch={String(prefetch)} />
  ),
}));

const fetched = vi.fn(async () => undefined);
let root: Root;
let host: HTMLDivElement;

beforeEach(async () => {
  // The header only wakes once per page load, so each test loads it fresh.
  vi.resetModules();
  fetched.mockClear();
  vi.stubGlobal("fetch", fetched);
  const { default: Navbar } = await import("../index");
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  await act(async () => root.render(<Navbar />));
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

const find = (selector: string) => {
  const found = host.querySelector(selector);
  if (!found) throw new Error(`Nothing matches ${selector}`);
  return found;
};
const fire = (target: Element, type: string) =>
  act(async () => {
    target.dispatchEvent(new Event(type, { bubbles: true }));
  });
/** The links whose whole page is being fetched ahead. */
const fetchedAhead = () => [
  ...host.querySelectorAll('a[data-prefetch="true"]'),
];

describe("the public header", () => {
  it("fetches nothing just because the page loaded", () => {
    expect(fetched).not.toHaveBeenCalled();
    expect(fetchedAhead()).toHaveLength(0);
  });

  it.each(["pointerover", "focusin", "pointerdown", "touchstart"])(
    "wakes the database on %s of a sign-in link",
    async (type) => {
      await fire(find('a[href="/login"]'), type);
      expect(fetched).toHaveBeenCalledExactlyOnceWith("/api/wake", {
        priority: "low",
      });
    },
  );

  it("wakes only once, and stays quiet when that fails", async () => {
    fetched.mockRejectedValueOnce(new Error("offline"));
    await fire(find('a[href="/login"]'), "pointerover");
    await fire(find('a[href="/login"]'), "pointerdown");
    expect(fetched).toHaveBeenCalledTimes(1);
  });

  it("leaves the database alone on other links", async () => {
    await fire(find('a[href="/events"]'), "pointerdown");
    expect(fetched).not.toHaveBeenCalled();
  });

  it.each([
    ['nav[aria-label="Main"] a[href="/bootcamp"]', "pointerover"],
    ['nav[aria-label="Main"] a[href="/events"]', "focusin"],
    ['nav[aria-label="Menu"] a[href="/projects"]', "pointerover"],
    ['a[href="/"]', "focusin"],
  ])("fetches %s ahead on %s", async (selector, type) => {
    await fire(find(selector), type);
    expect(fetchedAhead()).toEqual([find(selector)]);
  });

  it("does not fetch the other pages ahead", async () => {
    await fire(find('a[href="/team"]'), "pointerover");
    expect(fetchedAhead()).toHaveLength(0);
  });
});
