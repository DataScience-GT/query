// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { BootcampMaterialsTable } from "../BootcampMaterialsTable";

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
const headings = () =>
  [...host.querySelectorAll("thead th")].map((th) => th.textContent);
const row = (n: number) => host.querySelectorAll("tbody tr")[n - 1];
const phoneWeek = (n: number) => host.querySelectorAll("ol li")[n - 1];

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  // Past every opening day below: the browser's clock decides nothing.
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

describe("BootcampMaterialsTable", () => {
  it("lists a week that has not opened by title and opening day", () => {
    act(() =>
      root.render(
        <BootcampMaterialsTable
          term="Fall 2026"
          rows={[
            week(1, { opensAt: new Date("2027-01-05T05:00:00Z") }),
            week(2, {
              opensAt: new Date("2027-01-26T05:00:00Z"),
              materialsKey: null,
              isPublished: false,
            }),
          ]}
        />,
      ),
    );

    expect(headings()).not.toContain("Date");
    expect(row(1)?.querySelector("a")?.getAttribute("href")).toBe(
      "/api/bootcamp/materials/w1/materials",
    );
    expect(row(1)?.textContent).toContain("Not posted");
    expect(row(2)?.textContent).toBe("2Topic 2Opens January 26");
    expect(row(2)?.querySelector("a")).toBeNull();
    expect(host.textContent).not.toContain("after the workshop");
  });

  it("stacks a member's weeks for a phone, recording first", () => {
    act(() =>
      root.render(
        <BootcampMaterialsTable
          term="Fall 2026"
          rows={[
            week(1, {
              opensAt: new Date("2027-01-05T05:00:00Z"),
              recordingUrl: "https://example.com/r",
              materialsFileName: "m.zip",
              materialsSizeBytes: 2000,
            }),
            week(2, {
              opensAt: new Date("2027-01-26T05:00:00Z"),
              isPublished: false,
            }),
          ]}
        />,
      ),
    );

    expect(
      [...(phoneWeek(1)?.querySelectorAll("dt") ?? [])].map(
        (term) => term.textContent,
      ),
    ).toEqual(["Recording", "Materials", "Solution"]);
    expect(
      [...(phoneWeek(1)?.querySelectorAll("a") ?? [])].map((a) =>
        a.getAttribute("href"),
      ),
    ).toEqual([
      "https://example.com/r",
      "/api/bootcamp/materials/w1/materials",
    ]);
    expect(phoneWeek(1)?.textContent).toContain("m.zip 2 KB");
    expect(phoneWeek(2)?.textContent).toBe("Week 2Topic 2Opens January 26");
  });

  it("gives an officer the table alone", () => {
    act(() =>
      root.render(
        <BootcampMaterialsTable
          term="Fall 2026"
          rows={[week(1)]}
          onEdit={() => {}}
        />,
      ),
    );

    expect(host.querySelector("ol")).toBeNull();
    expect(row(1)).toBeDefined();
  });

  it("keeps the dates of a spring's own sessions beside the recordings", () => {
    act(() =>
      root.render(
        <BootcampMaterialsTable
          term="Fall 2025"
          rows={[
            week(1, { eventDate: new Date("2026-02-02T23:00:00Z") }),
            week(2, { opensAt: new Date("2026-01-12T05:00:00Z") }),
          ]}
        />,
      ),
    );

    expect(headings()).toContain("Date");
    expect(row(1)?.textContent).toContain("Feb 2");
  });

  it("keeps the session date for a cohort taught in person", () => {
    act(() =>
      root.render(<BootcampMaterialsTable term="Fall 2026" rows={[week(1)]} />),
    );

    expect(headings()).toContain("Date");
    expect(row(1)?.textContent).toContain("Posted after the workshop");
  });
});
