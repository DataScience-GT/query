// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";

import type { ApplicationFilter } from "../AttendeeStats";
import { AttendeeStats } from "../AttendeeStats";

Object.assign(globalThis, { React });
(
  globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

const stats = {
  total: 11,
  pending: 4,
  approved: 3,
  rejected: 1,
  waitlisted: 2,
  checked_in: 1,
};

let root: ReturnType<typeof createRoot> | undefined;
const mount = (
  filter: ApplicationFilter,
  onFilterChange: (f: ApplicationFilter) => void = () => undefined,
) => {
  const host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  act(() =>
    root?.render(
      <AttendeeStats
        stats={stats}
        filter={filter}
        onFilterChange={onFilterChange}
      />,
    ),
  );
  return host;
};
afterEach(() => {
  act(() => root?.unmount());
  document.body.innerHTML = "";
});

const buttons = (host: HTMLElement) =>
  Array.from(host.querySelectorAll("button"));
const byText = (host: HTMLElement, text: string) =>
  buttons(host).find((b) => b.textContent?.includes(text));

describe("AttendeeStats", () => {
  it("draws the four statuses as buttons, in the badge's words, with their counts", () => {
    const host = mount("all");
    const tiles = buttons(host).slice(0, 4);
    expect(tiles.map((t) => t.textContent)).toEqual([
      "Under review4",
      "Accepted3",
      "Not accepted1",
      "Checked in1",
    ]);
    // Buttons, so they take focus and read as controls, not as figures.
    expect(tiles.every((t) => t.getAttribute("aria-pressed") === "false")).toBe(
      true,
    );
  });

  it("holds the waitlist and the unconfirmed seats in the same filter group", () => {
    const host = mount("all");
    expect(host.querySelector('[role="group"]')).not.toBeNull();
    expect(byText(host, "Waitlisted")?.textContent).toContain("2");
    expect(byText(host, "Accepted, not confirmed")).toBeDefined();
  });

  it("marks the picked tile pressed and gives it a check", () => {
    const host = mount("approved");
    const picked = byText(host, "Accepted3");
    expect(picked?.getAttribute("aria-pressed")).toBe("true");
    expect(picked?.querySelector("svg")).not.toBeNull();
    expect(byText(host, "Under review4")?.querySelector("svg")).toBeNull();
  });

  it("picks a status, and shows everyone again when the picked one is pressed", () => {
    const onChange = vi.fn();
    const host = mount("pending", onChange);
    act(() => byText(host, "Accepted3")?.click());
    expect(onChange).toHaveBeenLastCalledWith("approved");
    act(() => byText(host, "Under review4")?.click());
    expect(onChange).toHaveBeenLastCalledWith("all");
  });

  it("treats accepted-not-confirmed as one more filter, not a separate switch", () => {
    const onChange = vi.fn();
    const host = mount("all", onChange);
    act(() => byText(host, "Accepted, not confirmed")?.click());
    expect(onChange).toHaveBeenLastCalledWith("unconfirmed");
    act(() => root?.unmount());
    document.body.innerHTML = "";

    const picked = mount("unconfirmed", onChange);
    expect(
      byText(picked, "Accepted, not confirmed")?.getAttribute("aria-pressed"),
    ).toBe("true");
    // Only one thing is filtered at a time.
    expect(
      buttons(picked).filter((b) => b.getAttribute("aria-pressed") === "true"),
    ).toHaveLength(1);
  });
});
