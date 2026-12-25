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

beforeEach(() => {
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});
afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

describe("BootcampMaterialsTable", () => {
  it("gives an officer each week with its date, files and state", () => {
    act(() =>
      root.render(
        <BootcampMaterialsTable
          term="Fall 2026"
          rows={[week(1, { eventDate: new Date("2026-09-14T22:00:00Z") })]}
          onEdit={() => {}}
          onDelete={() => {}}
          onSetPublished={() => {}}
        />,
      ),
    );

    expect(headings()).toEqual([
      "Week",
      "Date",
      "Workshop",
      "Materials",
      "Solution",
      "Recording",
      "Status",
      "Actions",
    ]);
    const row = host.querySelector("tbody tr");
    expect(row?.textContent).toContain("Mon, Sep 14");
    expect(row?.textContent).toContain("Posted after the workshop");
    expect(row?.textContent).toContain("Published");
    expect(row?.querySelector("a")?.getAttribute("href")).toBe(
      "/api/bootcamp/materials/w1/materials",
    );
  });
});
