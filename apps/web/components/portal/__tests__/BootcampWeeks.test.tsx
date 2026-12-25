// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { BootcampWeeks } from "../BootcampWeeks";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

vi.mock("@/lib/use-portal-context", () => ({
  READ_ONLY_TITLE: "Read-only",
  useReadOnly: () => false,
}));

let root: Root;
let host: HTMLDivElement;

const week = (n: number, more: object = {}) => ({
  id: `w${n}`,
  week: n,
  title: `Topic ${n}`,
  eventDate: null,
  materialsKey: `bootcamp/w${n}/materials.zip`,
  isPublished: true,
  ...more,
});
const render = (rows: React.ComponentProps<typeof BootcampWeeks>["rows"]) =>
  act(() => root.render(<BootcampWeeks rows={rows} label="Fall 2026 weeks" />));
const cards = () => [...host.querySelectorAll("ol > li")];
const titles = () =>
  cards().map((card) => card.querySelector("h3")?.textContent);

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  vi.setSystemTime(new Date("2027-06-01T17:00:00Z"));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
});

describe("BootcampWeeks", () => {
  it("shows a week that has not opened by title and opening day", () => {
    render([
      week(1, { opensAt: new Date("2027-01-05T05:00:00Z") }),
      week(2, {
        opensAt: new Date("2027-01-26T05:00:00Z"),
        materialsKey: null,
        isPublished: false,
      }),
    ]);

    expect(cards()[1]?.textContent).toBe("2Week 2: Topic 2Opens January 26");
    expect(cards()[1]?.querySelector("a")).toBeNull();
    expect(host.textContent).not.toContain("after the workshop");
  });

  it("links an open week's recording and files", () => {
    render([
      week(1, {
        opensAt: new Date("2027-01-05T05:00:00Z"),
        recordingUrl: "https://example.com/r",
        materialsFileName: "m.zip",
        materialsSizeBytes: 2000,
      }),
    ]);

    const card = cards()[0];
    expect(
      [...(card?.querySelectorAll("dt") ?? [])].map((term) => term.textContent),
    ).toEqual(["Recording", "Materials", "Solution"]);
    expect(
      [...(card?.querySelectorAll("a") ?? [])].map((a) =>
        a.getAttribute("href"),
      ),
    ).toEqual([
      "https://example.com/r",
      "/api/bootcamp/materials/w1/materials",
    ]);
    expect(card?.textContent).toContain("m.zip 2 KB");
    expect(card?.textContent).toContain("Not posted");
  });

  it("says once that a week has nothing posted", () => {
    render([week(1, { materialsKey: null })]);

    expect(cards()[0]?.querySelector("dl")).toBeNull();
    expect(host.textContent?.split("Posted after the workshop")).toHaveLength(
      2,
    );
  });

  it("leads with the newest open week of a spring", () => {
    const opensAt = new Date("2027-01-05T05:00:00Z");
    render([
      week(1, { opensAt }),
      week(2, { opensAt }),
      week(3, { opensAt, isPublished: false }),
    ]);

    expect(titles()).toEqual([
      "Week 2: Topic 2",
      "Week 1: Topic 1",
      "Week 3: Topic 3",
    ]);
  });

  it("leads with the first week of a spring before any has opened", () => {
    const opensAt = new Date("2028-01-04T05:00:00Z");
    render([
      week(2, { opensAt, isPublished: false }),
      week(1, { opensAt, isPublished: false }),
    ]);

    expect(titles()).toEqual(["Week 1: Topic 1", "Week 2: Topic 2"]);
  });

  it("leads with the next session of a fall, dated", () => {
    render([
      week(1, { eventDate: new Date("2027-05-20T22:00:00Z") }),
      week(2, { eventDate: new Date("2027-06-07T22:00:00Z") }),
      week(3, { eventDate: new Date("2027-06-14T22:00:00Z") }),
    ]);

    expect(titles()[0]).toBe("Week 2: Topic 2");
    expect(cards()[0]?.textContent).toContain("Mon, Jun 7");
    expect(cards()[0]?.textContent).toContain("Posted after the workshop");
  });

  it("keeps the dates of a spring's own sessions beside the recordings", () => {
    render([
      week(1, { eventDate: new Date("2026-02-02T23:00:00Z") }),
      week(2, { opensAt: new Date("2026-01-12T05:00:00Z") }),
    ]);

    expect(host.textContent).toContain("Feb 2");
  });
});
