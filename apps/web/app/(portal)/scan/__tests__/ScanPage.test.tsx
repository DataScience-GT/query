// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";

import ScanPage from "../ScanPage";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

// The two desks stand in for themselves: this tests the page around them. The
// page makes ScannerTab first and StaffCheckInTab second.
const stub = vi.hoisted(() => ({ made: 0 }));
vi.mock("next/dynamic", () => ({
  default: () => {
    const name = stub.made++ === 0 ? "hacker desk" : "staff desk";
    return () => <p>{name}</p>;
  },
}));
vi.mock("@/components/admin/hackathons/ScannerTab", () => ({
  ScannerTab: () => null,
}));
vi.mock("@/components/portal/ScanAccess", () => ({
  ScanAccess: ({ children }: { children: React.ReactNode }) => <>{children}</>,
}));
vi.mock("@/components/hackathon/DiscordCard", () => ({
  DiscordCard: () => null,
}));
vi.mock("@/lib/use-portal-context", () => ({
  usePortalContext: () => ({ data: { isScanner: true } }),
}));
vi.mock("@connectrpc/connect-query", () => ({
  useQuery: () => ({
    data: {
      items: [{ id: "h1", name: "Hacklytics Local", status: "in_progress" }],
    },
    isLoading: false,
  }),
}));

let mounted: { root: ReturnType<typeof createRoot>; el: HTMLElement }[] = [];
function render() {
  const el = document.createElement("div");
  document.body.appendChild(el);
  const root = createRoot(el);
  mounted.push({ root, el });
  act(() => root.render(<ScanPage />));
  const tabs = () => [...el.querySelectorAll<HTMLElement>('[role="tab"]')];
  return { el, tabs };
}

afterEach(() => {
  for (const { root, el } of mounted) {
    act(() => root.unmount());
    el.remove();
  }
  mounted = [];
});

describe("ScanPage", () => {
  it("is the hackathon check-in desk, and says whom it is for", () => {
    const { el } = render();
    expect(el.querySelector("h1")?.textContent).toBe("Check-in desk");
    expect(el.textContent).toContain("hackers, judges and volunteers");
    // The one live hackathon is already chosen, so it leads the page.
    expect(el.textContent).toContain("Hacklytics Local");
    // Hackathon check-in only: nothing points at the club.
    expect(el.textContent?.toLowerCase()).not.toContain("club");
    expect(el.querySelector("main a[href='/scan/club']")).toBeNull();
  });

  it("offers two desks as a proper tablist with a panel", () => {
    const { el, tabs } = render();
    expect(tabs().map((t) => t.textContent)).toEqual([
      "Hackers",
      "Judges and volunteers",
    ]);
    expect(tabs().map((t) => t.getAttribute("aria-selected"))).toEqual([
      "true",
      "false",
    ]);
    // Only the selected tab is in the tab order; arrows move between them.
    expect(tabs().map((t) => t.tabIndex)).toEqual([0, -1]);
    const panel = el.querySelector('[role="tabpanel"]');
    expect(panel?.getAttribute("aria-labelledby")).toBe(tabs()[0]?.id);
    expect(tabs()[0]?.getAttribute("aria-controls")).toBe(panel?.id);
    expect(panel?.textContent).toBe("hacker desk");
  });

  it("moves to the other desk with the arrow keys, and wraps", () => {
    const { el, tabs } = render();
    const press = (key: string) =>
      act(() => {
        tabs()
          .find((t) => t.tabIndex === 0)
          ?.dispatchEvent(new KeyboardEvent("keydown", { key, bubbles: true }));
      });
    press("ArrowRight");
    expect(tabs()[1]?.getAttribute("aria-selected")).toBe("true");
    expect(el.querySelector('[role="tabpanel"]')?.textContent).toBe(
      "staff desk",
    );
    press("ArrowRight");
    expect(tabs()[0]?.getAttribute("aria-selected")).toBe("true");
    press("End");
    expect(tabs()[1]?.getAttribute("aria-selected")).toBe("true");
    press("Home");
    expect(tabs()[0]?.getAttribute("aria-selected")).toBe("true");
  });
});
