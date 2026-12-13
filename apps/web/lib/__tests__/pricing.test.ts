import { describe, expect, it } from "vitest";
import { formatCents, priceForCents } from "../pricing";

describe("pricing", () => {
  it("prices each plan with and without the bootcamp", () => {
    expect(priceForCents(false)).toBe(2500);
    expect(priceForCents(false, "semester")).toBe(1500);
    expect(priceForCents(true)).toBe(3500);
    expect(priceForCents(true, "semester")).toBe(2500);
  });

  it("formats cents as dollars", () => {
    expect(formatCents(1000)).toBe("$10.00");
  });
});
