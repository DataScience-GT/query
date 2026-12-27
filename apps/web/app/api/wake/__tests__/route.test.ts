import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const GO = "http://localhost:8080";
const go = vi.fn<typeof fetch>();

/** A fresh server: the route remembers when it last woke the database. */
async function server() {
  vi.resetModules();
  return (await import("../route")).GET;
}

beforeEach(() => {
  vi.useFakeTimers();
  vi.stubEnv("BACKEND_URL", GO);
  vi.stubGlobal("fetch", go);
  go.mockReset().mockImplementation(async () => new Response("ok"));
});

afterEach(() => {
  vi.useRealTimers();
  vi.unstubAllEnvs();
  vi.unstubAllGlobals();
});

describe("GET /api/wake", () => {
  it("reaches the database once in four minutes, and the CDN keeps the answer", async () => {
    const GET = await server();
    const first = await GET();
    await GET();

    expect(first.headers.get("cache-control")).toBe("public, max-age=240");
    expect(go).toHaveBeenCalledTimes(1);
    expect(go.mock.calls[0]?.[0]).toBe(`${GO}/healthz/db`);

    vi.advanceTimersByTime(3 * 60_000);
    const later = await GET();
    expect(later.headers.get("cache-control")).toBe("public, max-age=60");
    expect(go).toHaveBeenCalledTimes(1);

    vi.advanceTimersByTime(60_000);
    await GET();
    expect(go).toHaveBeenCalledTimes(2);
  });

  it("keeps nothing when the database does not answer", async () => {
    const GET = await server();
    go.mockImplementationOnce(async () => new Response("", { status: 503 }));

    const both = await Promise.all([GET(), GET()]);
    for (const failed of both) {
      expect(failed.status).toBe(200);
      expect(failed.headers.get("cache-control")).toBe("no-store");
    }
    expect(go).toHaveBeenCalledTimes(1);

    await GET();
    expect(go).toHaveBeenCalledTimes(2);
  });
});
