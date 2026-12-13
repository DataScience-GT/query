// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { describe, expect, it, vi } from "vitest";

import { HackerAnnouncements } from "../HackerAnnouncements";
import type * as ConnectQuery from "@connectrpc/connect-query";

Object.assign(globalThis, { React });
(
  globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

const mocks = vi.hoisted(() => ({ data: [] as unknown[] }));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<typeof ConnectQuery>()),
  useQuery: () => ({ data: { items: mocks.data } }),
}));

const long = "word ".repeat(80);
const older = {
  id: "a1",
  heading: "Parking",
  body: long,
  cta: undefined,
  sentAt: timestampFromDate(new Date("2026-11-01T12:00:00.000Z")),
};
const newer = {
  id: "a2",
  heading: "Doors open",
  body: "Short.",
  cta: undefined,
  sentAt: timestampFromDate(new Date("2026-11-02T12:00:00.000Z")),
};

describe("HackerAnnouncements", () => {
  // The list is newest first and refetched, so a new announcement lands above
  // the others; an index in the key would remount them and fold them shut.
  it("keeps an expanded announcement open when a newer one arrives above it", async () => {
    const container = document.createElement("div");
    document.body.appendChild(container);
    const root = createRoot(container);

    mocks.data = [older];
    await act(async () => root.render(<HackerAnnouncements hackathonId="h" />));
    const toggle = () => {
      const button = container.querySelector<HTMLButtonElement>(
        "button[aria-expanded]",
      );
      if (!button) throw new Error("no Show more button");
      return button;
    };
    await act(async () => toggle().click());
    expect(toggle().getAttribute("aria-expanded")).toBe("true");

    mocks.data = [newer, older];
    await act(async () => root.render(<HackerAnnouncements hackathonId="h" />));
    expect(toggle().getAttribute("aria-expanded")).toBe("true");

    await act(async () => root.unmount());
    container.remove();
  });

  it("renders two announcements with the same heading and time as two items", async () => {
    const error = vi.spyOn(console, "error").mockImplementation(() => {});
    const container = document.createElement("div");
    document.body.appendChild(container);
    const root = createRoot(container);

    mocks.data = [
      { ...newer, id: "b1" },
      { ...newer, id: "b2" },
    ];
    await act(async () => root.render(<HackerAnnouncements hackathonId="h" />));

    expect(container.querySelectorAll("article")).toHaveLength(2);
    expect(error).not.toHaveBeenCalled();

    await act(async () => root.unmount());
    container.remove();
    error.mockRestore();
  });
});
