import { forward } from "@/lib/rpc/forward";
import { afterEach, describe, expect, it, vi } from "vitest";

import { POST } from "../[...path]/route";

vi.mock("@query/core/server", () => ({
  siteOrigin: () => "https://query.example",
}));

vi.mock("@/lib/rpc/forward", async (importOriginal) => {
  const actual = await importOriginal<Record<string, unknown>>();
  return {
    ...actual,
    forward: vi.fn(async () => Response.json({ ok: Boolean(1) })),
  };
});

const call = (
  path: string[],
  headers: Record<string, string> = { origin: "https://query.example" },
) =>
  POST(
    new Request(`https://query.example/api/rpc/${path.join("/")}`, {
      method: "POST",
      headers,
      body: "{}",
    }),
    { params: Promise.resolve({ path }) },
  );

describe("/api/rpc", () => {
  afterEach(() => vi.clearAllMocks());

  it("forwards a same-origin call to a named method", async () => {
    const res = await call(["query.v1.UserService", "Me"]);
    expect(res.status).toBe(200);
    expect(forward).toHaveBeenCalledWith(
      expect.any(Request),
      "/rpc/query.v1.UserService/Me",
      expect.objectContaining({ requireSessionAbove: 1 << 20 }),
    );
  });

  it("refuses a cross-origin call before Go sees it", async () => {
    const res = await call(["query.v1.MemberService", "List"], {
      origin: "https://evil.example",
    });
    expect(res.status).toBe(403);
    expect(forward).not.toHaveBeenCalled();
  });

  it.each([
    ["query.v1.JudgingDeskService", "ActivateRoomLink"],
    ["internal", "AuthService"],
    ["query.v1.UserService", "Me", "extra"],
    ["query.v1.UserService", "../Me"],
    ["query.v1.User/Service", "Me"],
  ])("does not forward %j", async (...path) => {
    const res = await call(path);
    expect(res.status).toBe(404);
    expect(forward).not.toHaveBeenCalled();
  });
});
