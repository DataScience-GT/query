import { afterEach, describe, expect, it, vi } from "vitest";

vi.mock("@/lib/rpc/forward", () => ({
  forward: vi.fn(async () => Response.json({ removed: true })),
}));
vi.mock("@query/core/server", () => ({ siteOrigin: () => "https://query.test" }));

import { forward } from "@/lib/rpc/forward";
import { DELETE, POST } from "../route";

const upload = (headers: Record<string, string>) =>
  new Request("https://query.test/api/resume", {
    method: "POST",
    body: "%PDF-1.4",
    headers,
  });

describe("/api/resume", () => {
  afterEach(() => vi.clearAllMocks());

  it("refuses a cross-origin upload before Go sees it", async () => {
    const res = await POST(
      upload({ origin: "https://evil.test" }) as never,
    );
    expect(res.status).toBe(403);
    expect(forward).not.toHaveBeenCalled();
  });

  it("refuses a declared oversize before reading it", async () => {
    const res = await POST(
      upload({
        origin: "https://query.test",
        "content-length": String(3 * 1024 * 1024),
      }) as never,
    );
    expect(res.status).toBe(413);
    expect(forward).not.toHaveBeenCalled();
  });

  it("forwards a same-origin upload and a removal", async () => {
    await POST(upload({ origin: "https://query.test" }) as never);
    await DELETE(
      new Request("https://query.test/api/resume", { method: "DELETE" }) as never,
    );
    expect(forward).toHaveBeenCalledTimes(2);
    expect(vi.mocked(forward).mock.calls[0]?.[1]).toBe("/files/resume");
  });
});
