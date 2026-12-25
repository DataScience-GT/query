import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import {
  daysLeftLabel,
  membershipLabel,
  MembershipStatus,
} from "../MembershipStatus";

Object.assign(globalThis, { React });

const render = (
  state: React.ComponentProps<typeof MembershipStatus>["state"],
) => renderToStaticMarkup(React.createElement(MembershipStatus, { state }));

// Noon UTC is the same calendar day in Atlanta, so the long date is stable.
const ENDS = new Date("2027-10-19T16:00:00Z");

describe("MembershipStatus", () => {
  it("shows a member and the end date in full", () => {
    const html = render({ isMember: true, hasLapsed: false, expiresAt: ENDS });
    expect(html).toContain(">Member<");
    expect(html).toContain("Active until October 19, 2027");
  });

  it("marks the status line as a live region in every state", () => {
    for (const state of [
      { isMember: true, hasLapsed: false, expiresAt: ENDS },
      { isMember: false, hasLapsed: true, expiresAt: ENDS },
      { isMember: false, hasLapsed: false },
    ]) {
      expect(render(state).match(/role="status"/g)).toHaveLength(1);
    }
  });

  it("says nothing about days left while the term is long", () => {
    const html = render({
      isMember: true,
      hasLapsed: false,
      expiresAt: ENDS,
      daysRemaining: 200,
    });
    expect(html).not.toContain("days left");
  });

  it("says when the next year starts only once a renewal is offered", () => {
    const member = { isMember: true, hasLapsed: false, expiresAt: ENDS };
    const starts = "The new year starts when this one ends.";
    expect(render({ ...member, daysRemaining: 30 })).toContain(starts);
    expect(render({ ...member, daysRemaining: 31 })).not.toContain(starts);
  });

  it("counts the days down once 30 or fewer remain", () => {
    expect(
      render({
        isMember: true,
        hasLapsed: false,
        expiresAt: ENDS,
        daysRemaining: 12,
      }),
    ).toContain("12 days left");
    expect(
      render({
        isMember: true,
        hasLapsed: false,
        expiresAt: ENDS,
        daysRemaining: 1,
      }),
    ).toContain("1 day left");
  });

  it("marks a lapsed membership and a person who never joined", () => {
    expect(
      render({ isMember: false, hasLapsed: true, expiresAt: ENDS }),
    ).toContain("Lapsed on October 19, 2027");
    expect(render({ isMember: false, hasLapsed: false })).toContain(
      "Not a member",
    );
  });
});

describe("membershipLabel", () => {
  it("is the one set of words and colours for every page", () => {
    expect(
      membershipLabel({ isMember: true, hasLapsed: false, expiresAt: ENDS }),
    ).toEqual({ tone: "success", text: "Active until October 19, 2027" });
    expect(
      membershipLabel({ isMember: false, hasLapsed: true, expiresAt: ENDS }),
    ).toEqual({ tone: "warning", text: "Lapsed on October 19, 2027" });
    expect(membershipLabel({ isMember: false, hasLapsed: false })).toEqual({
      tone: "neutral",
      text: "Not a member",
    });
  });
});

describe("daysLeftLabel", () => {
  const member = { isMember: true, hasLapsed: false };

  it("starts at 30 days and not before", () => {
    expect(daysLeftLabel({ ...member, daysRemaining: 31 })).toBeNull();
    expect(daysLeftLabel({ ...member, daysRemaining: 30 })).toBe(
      "30 days left",
    );
    expect(daysLeftLabel({ ...member, daysRemaining: 1 })).toBe("1 day left");
  });

  it("says nothing for a non-member or an unknown count", () => {
    expect(daysLeftLabel({ ...member })).toBeNull();
    expect(
      daysLeftLabel({ isMember: false, hasLapsed: true, daysRemaining: 3 }),
    ).toBeNull();
  });
});
