import { create } from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { afterEach, describe, expect, it, vi } from "vitest";

import { StatusServiceSummaryResponseSchema } from "@query/contract/gen/query/v1/status_pb";

import { loadStatus } from "../load";

const mocks = vi.hoisted(() => ({ summary: vi.fn() }));

vi.mock("@/lib/rpc/public", () => ({
  publicClient: () => ({ summary: mocks.summary }),
}));

afterEach(() => {
  mocks.summary.mockReset();
});

describe("loadStatus", () => {
  it("reports Down with empty history when Go does not answer", async () => {
    mocks.summary.mockRejectedValue(new Error("unavailable"));
    const errors = vi.spyOn(console, "error").mockImplementation(() => {});
    const data = await loadStatus();
    expect(data.live.dbOk).toBe(false);
    expect(data.summary.level).toBe("down");
    expect(data.historyOk).toBe(false);
    expect(data.hours.every((hour) => hour === null)).toBe(true);
    errors.mockRestore();
  });

  it("maps Go's summary: absent p99 is null, history flag is kept", async () => {
    const start = new Date(Math.floor(Date.now() / 300000) * 300000);
    mocks.summary.mockResolvedValue(
      create(StatusServiceSummaryResponseSchema, {
        live: { dbOk: true, dbMs: 4, checkedAt: timestampFromDate(new Date()) },
        historyOk: false,
        hours: [
          {
            start: timestampFromDate(start),
            requests: 10,
            errors: 0,
            p95Ms: 80,
            dbOk: true,
            dbMs: 3,
          },
        ],
      }),
    );
    const data = await loadStatus();
    expect(data.live).toMatchObject({ dbOk: true, dbMs: 4 });
    expect(data.historyOk).toBe(false);
    const bucket = data.hours.find((hour) => hour !== null);
    expect(bucket).toMatchObject({
      t: start.getTime(),
      requests: 10,
      p95Ms: 80,
      p99Ms: null,
    });
  });
});
