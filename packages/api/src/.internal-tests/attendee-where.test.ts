import { describe, expect, it } from "vitest";
import { EDGE_WHITESPACE } from "../routers/hackathon/admin/attendee-where";

// The server trims a school with EDGE_WHITESPACE; the roster's dropdown trims
// the labels it gets back with String.prototype.trim. A character in one set and
// not the other makes a college that lists as one option but filters into
// another, and no database test sees it unless it uses that exact character.
describe("EDGE_WHITESPACE", () => {
  it("is exactly what String.prototype.trim strips", () => {
    const edge = new RegExp(`^${EDGE_WHITESPACE.replace(/\+$/, "")}$`);
    const disagree: string[] = [];
    for (let code = 0; code <= 0xffff; code++) {
      const ch = String.fromCharCode(code);
      if (edge.test(ch) !== (ch.trim() === "")) {
        disagree.push(`U+${code.toString(16).padStart(4, "0")}`);
      }
    }
    expect(disagree).toEqual([]);
  });
});
