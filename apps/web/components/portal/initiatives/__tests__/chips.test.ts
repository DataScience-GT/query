import { describe, expect, it } from "vitest";

import { leaderLabel, seatLabel } from "../chips";

describe("seatLabel", () => {
  it("counts seats against the cap in one format", () => {
    expect(seatLabel(2, 6)).toBe("2 of 6 seats");
    expect(seatLabel(0, 6)).toBe("0 of 6 seats");
    expect(seatLabel(1, 1)).toBe("1 of 1 seat");
  });

  it("says no cap, and keeps the count, instead of printing a cap of zero", () => {
    expect(seatLabel(4, null)).toBe("4 on the team · no cap");
    expect(seatLabel(0, undefined)).toBe("0 on the team · no cap");
  });
});

describe("leaderLabel", () => {
  it("names the leader", () => {
    expect(leaderLabel("Ada Admin")).toBe("Led by Ada Admin");
  });

  it("does not claim a project has no leader when the name is missing", () => {
    expect(leaderLabel(null)).toBe("Led by a project leader");
    expect(leaderLabel(undefined)).toBe("Led by a project leader");
    expect(leaderLabel("")).toBe("Led by a project leader");
  });
});
