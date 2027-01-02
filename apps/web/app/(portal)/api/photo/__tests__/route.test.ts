import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("@/lib/rpc/forward", () => ({
  forward: vi.fn(async () => new Response("image")),
}));

import { forward } from "@/lib/rpc/forward";
import { GET } from "../[name]/route";

const get = (name: string) =>
  GET(new Request("https://query.test/api/photo/x") as never, {
    params: Promise.resolve({ name }),
  });

describe("/api/photo/[name]", () => {
  afterEach(() => vi.clearAllMocks());

  it("asks Go for the photo by name", async () => {
    await get("abc.png");
    expect(vi.mocked(forward).mock.calls[0]?.[1]).toBe("/files/photo/abc.png");
  });

  it("cannot be steered to another Go route", async () => {
    await get("../resume/me");
    expect(vi.mocked(forward).mock.calls[0]?.[1]).toBe(
      "/files/photo/..%2Fresume%2Fme",
    );
  });
});
