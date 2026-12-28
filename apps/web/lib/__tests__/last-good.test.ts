import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { lastGood } from "../rpc/public";

const MINUTE = 60_000;

beforeEach(() => {
  vi.useFakeTimers();
  vi.spyOn(console, "warn").mockImplementation(() => {});
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
});

describe("lastGood", () => {
  it("serves a fresh answer without asking again", async () => {
    const read = vi.fn(async () => "one");
    expect(await lastGood("fresh", read)).toBe("one");
    await vi.advanceTimersByTimeAsync(4 * MINUTE);
    expect(await lastGood("fresh", read)).toBe("one");
    expect(read).toHaveBeenCalledTimes(1);
  });

  it("returns an old answer at once and refreshes it once", async () => {
    await lastGood("old", async () => "one");
    await vi.advanceTimersByTimeAsync(5 * MINUTE);
    let answer: (value: string) => void = () => {};
    const read = vi.fn(
      () =>
        new Promise<string>((resolve) => {
          answer = resolve;
        }),
    );
    expect(await lastGood("old", read)).toBe("one");
    expect(await lastGood("old", read)).toBe("one");
    expect(read).toHaveBeenCalledTimes(1);
    answer("two");
    await vi.advanceTimersByTimeAsync(0);
    expect(await lastGood("old", read)).toBe("two");
  });

  it("keeps the answer when a refresh fails, and tries again", async () => {
    await lastGood("down", async () => "one");
    await vi.advanceTimersByTimeAsync(5 * MINUTE);
    const read = vi.fn(async (): Promise<string> => {
      throw new Error("down");
    });
    expect(await lastGood("down", read)).toBe("one");
    await vi.advanceTimersByTimeAsync(0);
    expect(await lastGood("down", read)).toBe("one");
    expect(read).toHaveBeenCalledTimes(2);
  });

  it("waits for Go once the answer is half an hour old", async () => {
    await lastGood("stale", async () => "one");
    await vi.advanceTimersByTimeAsync(30 * MINUTE);
    expect(await lastGood("stale", async () => "two")).toBe("two");
  });

  it("falls back to a half hour old answer when Go fails", async () => {
    await lastGood("stale-down", async () => "one");
    await vi.advanceTimersByTimeAsync(30 * MINUTE);
    const read = async (): Promise<string> => {
      throw new Error("down");
    };
    expect(await lastGood("stale-down", read)).toBe("one");
  });

  it("throws with nothing held, and remembers no failure", async () => {
    await expect(
      lastGood("cold", async () => {
        throw new Error("down");
      }),
    ).rejects.toThrow("down");
    expect(await lastGood("cold", async () => "one")).toBe("one");
  });
});
