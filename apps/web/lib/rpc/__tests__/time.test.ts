import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { describe, expect, it } from "vitest";

import { toDate } from "../time";

describe("toDate", () => {
  const moment = new Date("2026-11-06T14:30:00.250Z");

  it("reads a protobuf Timestamp, with its milliseconds", () => {
    expect(toDate(timestampFromDate(moment)).getTime()).toBe(moment.getTime());
  });

  it("reads what a tRPC response held, a Date, an ISO string or epoch milliseconds", () => {
    expect(toDate(moment).getTime()).toBe(moment.getTime());
    expect(toDate(moment.toISOString()).getTime()).toBe(moment.getTime());
    expect(toDate(moment.getTime()).getTime()).toBe(moment.getTime());
  });
});
