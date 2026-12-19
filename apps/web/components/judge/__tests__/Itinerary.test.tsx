// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";

import { Itinerary } from "../Itinerary";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const NOW = Date.parse("2027-02-20T14:00:00Z");
const at = (minutes: number) => new Date(NOW + minutes * 60_000);

const item = (id: string, over: Record<string, unknown> = {}) => ({
  id,
  entryId: `entry-${id}`,
  challengeId: `challenge-${id}`,
  title: `Project ${id}`,
  roomId: "room",
  roomName: "1116",
  roomKind: "room",
  buildingName: "Klaus",
  startsAt: at(5),
  deadlineAt: at(15),
  challengeLabel: "General",
  graded: false,
  takenOver: false,
  inRoom: true,
  ...over,
});

const stub = vi.hoisted(() => ({ presentations: [] as unknown[] }));
vi.mock("../use-itinerary", () => ({
  useItinerary: () => ({
    data: { presentations: stub.presentations, serverNow: undefined },
    dataUpdatedAt: 0,
  }),
}));
vi.mock("../use-server-now", () => ({ useServerNow: () => NOW }));

let mounted: { root: ReturnType<typeof createRoot>; el: HTMLElement }[] = [];
function render(
  presentations: unknown[],
  props: { judgingOpen?: boolean; onOpen?: () => void } = {},
) {
  stub.presentations = presentations;
  const el = document.createElement("div");
  document.body.appendChild(el);
  const root = createRoot(el);
  mounted.push({ root, el });
  act(() =>
    root.render(
      <Itinerary
        hackathonId="h1"
        judgingOpen={props.judgingOpen ?? true}
        onOpen={props.onOpen ?? (() => {})}
      />,
    ),
  );
  const buttons = () =>
    [...el.querySelectorAll("button")].map((b) => b.textContent);
  return { el, buttons };
}

afterEach(() => {
  for (const { root, el } of mounted) {
    act(() => root.unmount());
    el.remove();
  }
  mounted = [];
});

describe("Itinerary", () => {
  it("renders nothing for a judge with no assignments", () => {
    const { el } = render([]);
    expect(el.textContent).toBe("");
  });

  it("counts what is graded and gives each presentation its state", () => {
    const { el } = render([
      item("a", { graded: true, startsAt: at(-30) }),
      item("b", { startsAt: at(-1) }),
      item("c", { takenOver: true, startsAt: at(10) }),
      item("d", { startsAt: at(30) }),
    ]);
    expect(el.textContent).toContain("1 of 4 graded");
    const text = el.textContent ?? "";
    for (const state of ["Graded", "Next", "Being graded", "Not started"]) {
      expect(text).toContain(state);
    }
    expect(text).toContain("Presenting now");
  });

  it("puts the one primary button on the next project and opens it", () => {
    const onOpen = vi.fn();
    const { el, buttons } = render(
      [item("a", { graded: true }), item("b"), item("c")],
      { onOpen },
    );
    expect(buttons()).toEqual(["Start grading"]);
    const start = el.querySelector("button") as HTMLButtonElement;
    expect(start.className).toContain("bg-accent");
    expect(start.closest("li")?.textContent).toContain("Project b");
    act(() => start.click());
    expect(onOpen).toHaveBeenCalledWith("entry-b", "challenge-b");
  });

  it("offers no start before judging opens", () => {
    const { buttons } = render([item("a")], { judgingOpen: false });
    expect(buttons()).toEqual([]);
  });

  it("says where to go when the judge is not seated for the next one", () => {
    const { el, buttons } = render([
      item("a", { inRoom: false, roomName: "2443" }),
    ]);
    expect(buttons()).toEqual([]);
    expect(el.textContent).toContain("You are not seated there");
    expect(el.textContent).toContain("2443");
  });

  it("says so when everything assigned is done", () => {
    const { el, buttons } = render([item("a", { graded: true })]);
    expect(buttons()).toEqual([]);
    expect(el.textContent).toContain("1 of 1 graded");
    expect(el.textContent).toContain("Nothing left to judge");
  });
});
