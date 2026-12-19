import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import type { DeskContext } from "../desk";
import { JudgeCheckIn, JudgePassCard, JudgePassRow } from "../JudgeCheckIn";

// A static render: the screen has no state of its own. The desk polls its
// context and swaps this out once staff check the judge in.

Object.assign(globalThis, { React });

vi.mock("next/link", () => ({
  default: ({
    href,
    className,
    children,
  }: {
    href: string;
    className?: string;
    children: React.ReactNode;
  }) => React.createElement("a", { href, className }, children),
}));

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
  it("names the page for the hackathon and says the judge is not checked in", () => {
    const html = renderToStaticMarkup(
      <JudgeCheckIn context={context("roster-1")} />,
    );
    expect(html).toMatch(/<h1[^>]*>Hacklytics 2027<\/h1>/);
    expect(html).toContain("Not checked in yet");
    expect(html).toContain("Judging as Grace Hopper");
    expect(html).toContain('href="/judge"');
  });

  it("shows the pass to scan", () => {
    const html = renderToStaticMarkup(
      <JudgeCheckIn context={context("roster-1")} />,
    );
    expect(html).toContain("Show this pass at the registration desk");
    expect(html).toContain('aria-label="Your judge check-in pass"');
    expect(html).toContain("<svg");
  });

  it("tells a judge with no roster row to ask an organizer, with no pass", () => {
    const html = renderToStaticMarkup(<JudgeCheckIn context={context(null)} />);
    expect(html).toContain("You are not on this hackathon&#x27;s judge roster");
    // Not "not checked in yet": there is nothing to check in.
    expect(html).toContain("Not on the judge list");
    expect(html).not.toContain("Not checked in yet");
    expect(html).not.toContain("<svg");
  });
});

describe("JudgePassCard", () => {
  const html = renderToStaticMarkup(
    <JudgePassCard
      hackathonId="h"
      hackathonName="Hacklytics 2027"
      passId="roster-1"
    />,
  );

  it("says which hackathon the pass is for and what to do with it", () => {
    expect(html).toContain("Hacklytics 2027");
    expect(html).toContain("Show this pass at the registration desk");
  });

  it("draws the same pass the desk gate does", () => {
    expect(html).toContain('aria-label="Your judge check-in pass"');
    expect(html).toContain("<svg");
  });
});

describe("JudgePassRow", () => {
  it("is one tap target with a QR thumbnail, and no code text beside it", () => {
    const html = renderToStaticMarkup(
      <JudgePassRow hackathonId="h" passId="roster-1" />,
    );
    expect(html).toContain("<svg");
    expect(html).toContain('aria-label="Show your check-in pass full screen"');
    expect(html).toContain("Your check-in pass");
    expect(html).toContain("Show");
    // QR only: the pass id never shows as text.
    expect(html).not.toContain("roster-1");
    // The full-screen pass is not rendered until it is asked for.
    expect(html).not.toContain('role="dialog"');
  });
});
