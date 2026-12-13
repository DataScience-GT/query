import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { POST } from "../route";

const GO = "http://localhost:18021";
const SECRET = "s3cret-token-value";

type Sent = { url: string; method?: string; headers: Headers };
let sent: Sent[];
let answer: () => Response;

const json = (body: unknown, status = 200, headers: HeadersInit = {}) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json", ...headers },
  });

beforeEach(() => {
  sent = [];
  answer = () =>
    json(
      { claimed: 3, sent: 2, failed: 1, discord: { checked: 2, synced: 1 } },
      200,
      { "cache-control": "no-store" },
    );
  vi.stubEnv("BACKEND_URL", GO);
  vi.stubEnv("NEXTAUTH_URL", "https://query.example");
  vi.spyOn(globalThis, "fetch").mockImplementation((async (
    url: string,
    init: RequestInit,
  ) => {
    sent.push({
      url: String(url),
      method: init.method,
      headers: new Headers(init.headers),
    });
    return answer();
  }) as unknown as typeof fetch);
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
});

const call = (headers: Record<string, string> = {}) =>
  POST(
    new Request("https://query.example/api/cron/application-reminders", {
      method: "POST",
      headers: { "x-forwarded-for": "203.0.113.9", ...headers },
    }),
  );

describe("POST /api/cron/application-reminders", () => {
  it("passes the bearer to Go's cron route and gives back what it answers", async () => {
    const res = await call({ authorization: `Bearer ${SECRET}` });

    expect(sent).toHaveLength(1);
    expect(sent[0]?.url).toBe(`${GO}/cron/application-reminders`);
    expect(sent[0]?.method).toBe("POST");
    expect(sent[0]?.headers.get("authorization")).toBe(`Bearer ${SECRET}`);
    expect(res.status).toBe(200);
    expect(res.headers.get("cache-control")).toBe("no-store");
    expect(await res.json()).toEqual({
      claimed: 3,
      sent: 2,
      failed: 1,
      discord: { checked: 2, synced: 1 },
    });
  });

  it("tells Go the address the call came from, which is what its limit is keyed on", async () => {
    await call({ authorization: `Bearer ${SECRET}` });

    expect(sent[0]?.headers.get("x-query-client-ip")).toBe("203.0.113.9");
  });

  it("sends nothing else the caller put on the request", async () => {
    await call({
      authorization: `Bearer ${SECRET}`,
      cookie: "__Secure-authjs.session-token=tok",
      "x-query-session": "forged",
      "x-query-client-ip": "1.2.3.4",
    });

    const headers = sent[0]?.headers;
    expect(headers?.get("cookie")).toBeNull();
    expect(headers?.get("x-query-session")).toBe("tok");
    expect(headers?.get("x-query-client-ip")).toBe("203.0.113.9");
  });

  it("gives back Go's 404, 401 and 429 as they are", async () => {
    for (const [status, body] of [
      [404, "Not found"],
      [401, JSON.stringify({ error: "Unauthorized" })],
      [429, JSON.stringify({ error: "Too many requests" })],
    ] as const) {
      answer = () => new Response(body, { status });
      const res = await call({ authorization: "Bearer nope" });
      expect(res.status).toBe(status);
      expect(await res.text()).toBe(body);
    }
  });

  it("answers 503 and calls nothing when BACKEND_URL is not set", async () => {
    vi.stubEnv("BACKEND_URL", "");
    const res = await call({ authorization: `Bearer ${SECRET}` });

    expect(res.status).toBe(503);
    expect(sent).toHaveLength(0);
  });
});
