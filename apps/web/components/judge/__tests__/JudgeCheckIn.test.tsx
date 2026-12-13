import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";
import { JudgeCheckIn } from "../JudgeCheckIn";
import type { DeskContext } from "../desk";

// A static render: the screen has no state of its own. The desk polls its
// context and swaps this out once staff check the judge in.

Object.assign(globalThis, { React });

const context = (passId: string | null) =>
  ({
    kind: "member",
    admitted: true,
    needsName: false,
    judge: { id: "u", displayName: "Grace Hopper" },
    hackathon: { id: "h", name: "Hacklytics 2027" },
    checkIn: { checkedIn: false, passId },
  }) as unknown as DeskContext;

describe("JudgeCheckIn", () => {
  it("says the judge is not checked in and shows the pass to scan", () => {
    const html = renderToStaticMarkup(<JudgeCheckIn context={context("roster-1")} />);
    expect(html).toContain("not checked in yet");
    expect(html).toContain("Show this pass at the registration desk");
    expect(html).toContain("Grace Hopper");
    expect(html).toContain('aria-label="Your judge check-in pass"');
    expect(html).toContain("<svg");
  });

  it("tells a judge with no roster row to ask an organizer, with no pass", () => {
    const html = renderToStaticMarkup(<JudgeCheckIn context={context(null)} />);
    expect(html).toContain("You are not on this edition&#x27;s judge roster");
    expect(html).not.toContain("<svg");
  });
});
