import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import type { DeskContext } from "../desk";
import { GuestWaiting } from "../GuestWaiting";

// A static render: the screen has no state of its own. The desk polls its
// context and swaps this out once an organizer lets the guest in.

Object.assign(globalThis, { React });

const context = {
  kind: "guest",
  admitted: false,
  needsName: false,
  judge: { id: "j", displayName: "Remy" },
  hackathon: { id: "h", name: "Hacklytics 2027" },
  room: {
    id: "r",
    name: "Table 4",
    kind: "table",
    buildingName: "Hall A",
    challengeLabel: "Best Use of AI",
  },
} as unknown as DeskContext;

describe("GuestWaiting", () => {
  const html = renderToStaticMarkup(
    <GuestWaiting hackathonId="h" context={context} />,
  );

  it("names the guest and the station they will judge", () => {
    expect(html).toContain("Remy");
    expect(html).toContain("Best Use of AI at Table 4");
  });
});
