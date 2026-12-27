import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import {
  daysLeftLabel,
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

  it("starts the countdown at 30 days, when a renewal is offered", () => {
    const member = { isMember: true, hasLapsed: false, expiresAt: ENDS };
    expect(render({ ...member, daysRemaining: 30 })).toContain("30 days left");
    expect(render({ ...member, daysRemaining: 31 })).not.toContain("days left");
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
