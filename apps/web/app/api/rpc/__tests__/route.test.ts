import { forward } from "@/lib/rpc/forward";
import { lastGood } from "@/lib/rpc/public";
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

  it.each([
    ["query.v1.ClubEventService", "Update"],
    ["query.v1.ClubEventService", "CheckIn"],
    ["query.v1.ClubProjectService", "SetOpen"],
    ["query.v1.BootcampService", "UpsertSession"],
  ])("makes the public pages ask Go again after %s/%s", async (...path) => {
    const key = path.join("/");
    await lastGood(key, async () => "old");
    await call(path);
    expect(await lastGood(key, async () => "new")).toBe("new");
  });

  it.each([
    ["query.v1.ClubEventService", "ListAll"],
    ["query.v1.BootcampService", "AdminWorkshops"],
    ["query.v1.BootcampService", "SetEnrolled"],
    ["query.v1.UserService", "UpdateProfile"],
  ])("keeps the held answers after %s/%s", async (...path) => {
    const key = path.join("/");
    await lastGood(key, async () => "old");
    await call(path);
    expect(await lastGood(key, async () => "new")).toBe("old");
  });

  it("keeps the held answers when Go refuses a write", async () => {
    vi.mocked(forward).mockResolvedValueOnce(
      new Response(null, { status: 403 }),
    );
    await lastGood("refused", async () => "old");
    await call(["query.v1.ClubEventService", "Delete"]);
    expect(await lastGood("refused", async () => "new")).toBe("old");
  });

  it.each([500, 503, 504])(
    "makes the public pages ask Go again when a write ends in %i",
    async (status) => {
      vi.mocked(forward).mockResolvedValueOnce(
        new Response(null, { status }),
      );
      await lastGood(`failed ${status}`, async () => "old");
      await call(["query.v1.ClubEventService", "Update"]);
      expect(await lastGood(`failed ${status}`, async () => "new")).toBe("new");
    },
  );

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
