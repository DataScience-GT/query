import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it } from "vitest";

import { MembershipStatus } from "../MembershipStatus";

Object.assign(globalThis, { React });

const render = (
  state: React.ComponentProps<typeof MembershipStatus>["state"],
) => renderToStaticMarkup(React.createElement(MembershipStatus, { state }));

// Noon UTC is the same calendar day in Atlanta, so the long date is stable.
const ENDS = new Date("2027-10-19T16:00:00Z");

describe("MembershipStatus", () => {
  it("shows the end date in full for an active member", () => {
    const html = render({ isMember: true, hasLapsed: false, expiresAt: ENDS });
    expect(html).toContain("Active until October 19, 2027");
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
