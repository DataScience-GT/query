import { describe, expect, it } from "vitest";

import { leaderLabel, seatLabel } from "../chips";

describe("seatLabel", () => {
  it("counts seats against the cap in one format", () => {
    expect(seatLabel(2, 6)).toBe("2 of 6 seats");
    expect(seatLabel(0, 6)).toBe("0 of 6 seats");
    expect(seatLabel(1, 1)).toBe("1 of 1 seat");
  });

  it("calls an uncapped team open instead of printing a cap of zero", () => {
    expect(seatLabel(4, null)).toBe("Open team");
    expect(seatLabel(0, undefined)).toBe("Open team");
  });
});

describe("leaderLabel", () => {
  it("names the leader", () => {
    expect(leaderLabel("Ada Admin")).toBe("Led by Ada Admin");
  });

  it("says a project needs a lead instead of inventing a placeholder leader", () => {
    expect(leaderLabel(null)).toBe("Needs a lead");
    expect(leaderLabel(undefined)).toBe("Needs a lead");
    expect(leaderLabel("")).toBe("Needs a lead");
  });
});
