import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("@/lib/rpc/forward", () => ({
  forward: vi.fn(async () => new Response(null, { status: 204 })),
}));

import { forward } from "@/lib/rpc/forward";
import { POST } from "@/app/api/csp-report/route";

describe("POST /api/csp-report", () => {
  afterEach(() => vi.clearAllMocks());

  it("hands the report to Go with the 8KB body cap", async () => {
    const request = new Request("http://localhost/api/csp-report", {
      method: "POST",
      body: "{}",
    });
    const res = await POST(request as never);
    expect(res.status).toBe(204);
    expect(forward).toHaveBeenCalledWith(request, "/csp-report", {
      headers: ["content-type"],
      maxBodyBytes: 8 * 1024,
    });
  });
});
