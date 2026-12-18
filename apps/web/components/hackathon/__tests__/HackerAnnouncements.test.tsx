// @vitest-environment jsdom
import type * as ConnectQuery from "@connectrpc/connect-query";
import * as React from "react";
import { act } from "react";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createRoot } from "react-dom/client";
import { describe, expect, it, vi } from "vitest";

import { HackerAnnouncements } from "../HackerAnnouncements";

Object.assign(globalThis, { React });
(
  globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }
).IS_REACT_ACT_ENVIRONMENT = true;

const mocks = vi.hoisted(() => ({ data: [] as unknown[] }));

vi.mock("@connectrpc/connect-query", async (importOriginal) => ({
  ...(await importOriginal<typeof ConnectQuery>()),
  useQuery: () => ({ data: { items: mocks.data }, isLoading: false }),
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

describe("HackerAnnouncements panel", () => {
  const many = Array.from({ length: 5 }, (_, i) => ({
    ...newer,
    id: `m${i}`,
    heading: `Notice ${i}`,
  }));

  async function render() {
    const container = document.createElement("div");
    document.body.appendChild(container);
    const root = createRoot(container);
    await act(async () => root.render(<HackerAnnouncements hackathonId="h" />));
    return {
      container,
      done: async () => {
        await act(async () => root.unmount());
        container.remove();
      },
    };
  }

  it("shows the latest three, and the rest behind View all", async () => {
    mocks.data = many;
    const { container, done } = await render();
    expect(container.querySelectorAll("article")).toHaveLength(3);
    expect(container.querySelector("h2")?.textContent).toBe("Announcements");

    const viewAll = [...container.querySelectorAll("button")].find(
      (b) => b.textContent === "View all",
    );
    await act(async () => viewAll?.click());
    expect(container.querySelectorAll("article")).toHaveLength(5);
    expect(container.textContent).toContain("Show fewer");
    await done();
  });

  it("has no View all when there are three or fewer", async () => {
    mocks.data = many.slice(0, 3);
    const { container, done } = await render();
    expect(container.textContent).not.toContain("View all");
    await done();
  });

  it("keeps its place in the overview with a line when there is nothing yet", async () => {
    mocks.data = [];
    const { container, done } = await render();
    expect(container.querySelector("h2")?.textContent).toBe("Announcements");
    expect(container.textContent).toContain("No announcements yet.");
    await done();
  });
});
