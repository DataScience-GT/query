import { beforeEach, describe, expect, it, vi } from "vitest";
import type { NextRequest } from "next/server";
import { AuthVerifyStatus } from "@query/contract/gen/query/v1/authjs_pb";

// What Go answers. The charge for a wrong guess, the lock, the attempts and the
// session are Go's, and are tested there (internal/rpc/authjs); this route maps
// the answer to a response and sets the cookie.
const state = vi.hoisted(() => ({
  allowed: true,
  status: 0,
  verified: [] as { email: string; code: string }[],
  rated: 0,
}));

vi.mock("@query/core/server", () => ({
  siteOrigin: () => "https://query.example",
}));

vi.mock("@query/auth/backend", () => ({
  authService: () => ({
    checkRate: async () => {
      state.rated += 1;
      return { allowed: state.allowed };
    },
    verifyCode: async (request: { email: string; code: string }) => {
      state.verified.push(request);
      return {
        status: state.status,
        sessionToken: state.status === 1 ? "session-token" : "",
        sessionExpires: { seconds: 1_900_000_000n, nanos: 0 },
      };
    },
  }),
}));

const { POST } = await import("@/app/(portal)/api/auth/verify-email/route");

function request(
  code: string,
  headers: Record<string, string> = {
    "content-type": "application/json",
    origin: "https://query.example",
  },
) {
  return POST({
    json: async () => ({ code, email: "Member@GaTech.edu" }),
    headers: { get: (name: string) => headers[name.toLowerCase()] ?? null },
  } as unknown as NextRequest);
}

describe("verify-email answers", () => {
  beforeEach(() => {
    state.allowed = true;
    state.status = AuthVerifyStatus.WRONG_CODE;
    state.verified = [];
    state.rated = 0;
  });

  it("answers 401 for a wrong code, and hands Go the address as typed", async () => {
    const res = await request("000000");

    expect(res.status).toBe(401);
    expect(state.verified).toEqual([
      { email: "Member@GaTech.edu", code: "000000" },
    ]);
  });

  it("answers 401 the same way when no code is live", async () => {
    state.status = AuthVerifyStatus.NO_LIVE_CODE;
    const wrong = await request("000000");
    state.status = AuthVerifyStatus.WRONG_CODE;
    const none = await request("000000");

    expect(wrong.status).toBe(401);
    expect(await wrong.json()).toEqual(await none.json());
  });

  it("answers 401 with its own message for a code past its time", async () => {
    state.status = AuthVerifyStatus.EXPIRED;
    const res = await request("123456");

    expect(res.status).toBe(401);
    expect(((await res.json()) as { error: string }).error).toMatch(/expired/i);
  });

  it("answers 429 when the address is locked out, and tells the owner how to get in", async () => {
    state.status = AuthVerifyStatus.PAUSED;
    const res = await request("123456");

    expect(res.status).toBe(429);
    expect(((await res.json()) as { error: string }).error).toMatch(
      /sign-in link/i,
    );
  });

  it("answers 429 without asking Go to check the code when the limit is spent", async () => {
    state.allowed = false;
    const res = await request("123456");

    expect(res.status).toBe(429);
    expect(state.verified).toHaveLength(0);
  });

  it("sets the session cookie Go made, and nothing else of it", async () => {
    state.status = AuthVerifyStatus.OK;
    const res = await request("123456");

    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({
      success: true,
      redirectUrl: "/dashboard",
    });
    const cookie = res.headers.get("set-cookie") ?? "";
    expect(cookie).toContain("__Secure-authjs.session-token=session-token");
    expect(cookie).toMatch(/HttpOnly/i);
    expect(cookie).toMatch(/SameSite=lax/i);
  });

  it("leaves judging a missing or non-string code or address to Go, as strings", async () => {
    const res = await POST({
      json: async () => ({ code: 123456, email: null }),
      headers: {
        get: (name: string) =>
          ({
            "content-type": "application/json",
            origin: "https://query.example",
          })[name.toLowerCase()] ?? null,
      },
    } as unknown as NextRequest);

    expect(res.status).toBe(401);
    expect(state.rated).toBe(1);
    expect(state.verified).toEqual([{ email: "", code: "" }]);
  });
});

describe("verify-email request origin", () => {
  beforeEach(() => {
    state.allowed = true;
    state.status = AuthVerifyStatus.WRONG_CODE;
    state.verified = [];
  });

  it("rejects a cross-origin POST", async () => {
    const res = await request("123456", {
      "content-type": "application/json",
      origin: "https://evil.example",
    });
    expect(res.status).toBe(403);
  });

  it("rejects a non-JSON body", async () => {
    const res = await request("123456", {
      "content-type": "text/plain",
      origin: "https://query.example",
    });
    expect(res.status).toBe(403);
  });

  it("rejects a request with neither Origin nor same-origin Sec-Fetch-Site", async () => {
    const res = await request("123456", { "content-type": "application/json" });
    expect(res.status).toBe(403);
  });

  it("accepts Sec-Fetch-Site same-origin when Origin is absent", async () => {
    const res = await request("000000", {
      "content-type": "application/json",
      "sec-fetch-site": "same-origin",
    });
    // Past the gate: a wrong code is a 401, not a 403.
    expect(res.status).toBe(401);
  });
});
