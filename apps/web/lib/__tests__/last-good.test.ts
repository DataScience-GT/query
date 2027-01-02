import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { expirePublicAnswers, lastGood } from "../rpc/public";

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
    await vi.advanceTimersByTimeAsync(59 * MINUTE);
    expect(await lastGood("fresh", read)).toBe("one");
    expect(read).toHaveBeenCalledTimes(1);
  });

  it("returns an old answer at once and refreshes it once", async () => {
    await lastGood("old", async () => "one");
    await vi.advanceTimersByTimeAsync(60 * MINUTE);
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
    await vi.advanceTimersByTimeAsync(60 * MINUTE);
    const read = vi.fn(async (): Promise<string> => {
      throw new Error("down");
    });
    expect(await lastGood("down", read)).toBe("one");
    await vi.advanceTimersByTimeAsync(0);
    expect(await lastGood("down", read)).toBe("one");
    expect(read).toHaveBeenCalledTimes(2);
  });

  it("waits for Go once the answer is two hours old", async () => {
    await lastGood("stale", async () => "one");
    await vi.advanceTimersByTimeAsync(120 * MINUTE);
    expect(await lastGood("stale", async () => "two")).toBe("two");
  });

  it("falls back to a two hour old answer when Go fails", async () => {
    await lastGood("stale-down", async () => "one");
    await vi.advanceTimersByTimeAsync(120 * MINUTE);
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

  it("holds an answer for less when asked", async () => {
    const short = 15 * MINUTE;
    await lastGood("short", async () => "one", short);
    await vi.advanceTimersByTimeAsync(14 * MINUTE);
    expect(await lastGood("short", async () => "two", short)).toBe("one");
    await vi.advanceTimersByTimeAsync(16 * MINUTE);
    expect(await lastGood("short", async () => "two", short)).toBe("two");
  });

  it("asks Go again after a staff edit", async () => {
    await lastGood("edited", async () => "one");
    expirePublicAnswers();
    expect(await lastGood("edited", async () => "two")).toBe("two");
  });

  it("still has the old answer if Go is down after an edit", async () => {
    await lastGood("edit-down", async () => "one");
    expirePublicAnswers();
    const read = async (): Promise<string> => {
      throw new Error("down");
    };
    expect(await lastGood("edit-down", read)).toBe("one");
  });

  it("ignores a refresh that started before an edit", async () => {
    await lastGood("racing", async () => "one");
    await vi.advanceTimersByTimeAsync(60 * MINUTE);
    const slow = Promise.withResolvers<string>();
    await lastGood("racing", () => slow.promise);

    expirePublicAnswers();
    expect(await lastGood("racing", async () => "two")).toBe("two");
    slow.resolve("one");
    await vi.advanceTimersByTimeAsync(0);
    expect(await lastGood("racing", async () => "three")).toBe("two");
  });

  it("does not hold a first read that an edit overtook", async () => {
    const slow = Promise.withResolvers<string>();
    const first = lastGood("overtaken", () => slow.promise);
    expirePublicAnswers();
    slow.resolve("one");
    expect(await first).toBe("one");
    expect(await lastGood("overtaken", async () => "two")).toBe("two");
  });
});
