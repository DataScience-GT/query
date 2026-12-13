import { OPTIONS, POST } from "@/app/(portal)/api/judge-interest/route";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

// The form's rules (allow-list, honeypot, caps, limits, validation) are Go's and
// are tested there against the real route. This is the part that stays here: the
// route sends the form to Go, and what Go answers reaches the browser, CORS
// headers included, because the form is posted from another site.
const GO = "http://localhost:18026";
const ORIGIN = "https://hacklytics.io";

type Sent = { url: string; init: RequestInit & { headers: Headers } };
let sent: Sent[];
let answer: () => Response;

beforeEach(() => {
  sent = [];
  answer = () => Response.json({ ok: true });
  vi.stubEnv("BACKEND_URL", GO);
  vi.stubEnv("NEXTAUTH_URL", "https://query.example");
  vi.spyOn(globalThis, "fetch").mockImplementation((async (
    url: string,
    init: Sent["init"],
  ) => {
    sent.push({
      url: String(url),
      init: { ...init, headers: new Headers(init.headers) },
    });
    return answer();
  }) as unknown as typeof fetch);
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
});

/** The one call Go got. */
function call(): Sent {
  const [first] = sent;
  if (sent.length !== 1 || !first)
    throw new Error(`Go got ${sent.length} calls`);
  return first;
}

const form = { name: "Ada Lovelace", email: "ada@example.com", company: "AE" };

function post(headers: Record<string, string> = {}) {
  return new Request("http://localhost/api/judge-interest", {
    method: "POST",
    headers: {
      "content-type": "application/json",
      origin: ORIGIN,
      "x-forwarded-for": "203.0.113.7",
      ...headers,
    },
    body: JSON.stringify(form),
  });
}

describe("POST /api/judge-interest", () => {
  it("sends the form to Go with the origin it came from and the visitor's address", async () => {
    const res = await POST(post());

    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({ ok: true });
    expect(call().url).toBe(`${GO}/forms/judge-interest`);
    const { init } = call();
    expect(init.method).toBe("POST");
    expect(init.headers.get("origin")).toBe(ORIGIN);
    expect(init.headers.get("content-type")).toBe("application/json");
    expect(init.headers.get("x-query-client-ip")).toBe("203.0.113.7");
    expect(await new Response(init.body as BodyInit).json()).toEqual(form);
  });

  it("sends nothing else the visitor's browser put on the request", async () => {
    await POST(
      post({
        cookie: "__Secure-authjs.session-token=tok",
        authorization: "Bearer x",
        "x-query-client-ip": "1.2.3.4",
        "x-query-session": "stolen",
      }),
    );

    const { headers } = call().init;
    expect(headers.get("authorization")).toBeNull();
    expect(headers.get("cookie")).toBeNull();
    // Both identity headers are built here, from the cookie and the address.
    expect(headers.get("x-query-client-ip")).toBe("203.0.113.7");
    expect(headers.get("x-query-session")).toBe("tok");
  });

  it("gives the browser Go's CORS headers and its retry time, which it needs to read the answer", async () => {
    answer = () =>
      Response.json(
        { error: "Too many submissions. Please try again later." },
        {
          status: 429,
          headers: {
            vary: "Origin",
            "access-control-allow-origin": ORIGIN,
            "retry-after": "42",
          },
        },
      );

    const res = await POST(post());

    expect(res.status).toBe(429);
    expect(res.headers.get("access-control-allow-origin")).toBe(ORIGIN);
    expect(res.headers.get("vary")).toBe("Origin");
    expect(res.headers.get("retry-after")).toBe("42");
  });

  it("passes Go's refusal of another site through without its CORS headers", async () => {
    answer = () =>
      Response.json(
        { error: "This site cannot send this form." },
        { status: 403, headers: { vary: "Origin" } },
      );

    const res = await POST(post({ origin: "https://evil.example" }));

    expect(res.status).toBe(403);
    expect(res.headers.get("access-control-allow-origin")).toBeNull();
    expect(sent[0]?.init.headers.get("origin")).toBe("https://evil.example");
  });

  it("answers 503 when no backend is configured", async () => {
    vi.stubEnv("BACKEND_URL", "");

    const res = await POST(post());

    expect(res.status).toBe(503);
    expect(sent).toEqual([]);
  });
});

describe("OPTIONS /api/judge-interest", () => {
  it("answers the preflight with what Go allows", async () => {
    answer = () =>
      new Response(null, {
        status: 204,
        headers: {
          vary: "Origin",
          "access-control-allow-origin": ORIGIN,
          "access-control-allow-methods": "POST, OPTIONS",
          "access-control-allow-headers": "Content-Type",
          "access-control-max-age": "86400",
        },
      });

    const res = await OPTIONS(
      new Request("http://localhost/api/judge-interest", {
        method: "OPTIONS",
        headers: { origin: ORIGIN },
      }),
    );

    expect(res.status).toBe(204);
    expect(sent[0]?.url).toBe(`${GO}/forms/judge-interest`);
    expect(sent[0]?.init.method).toBe("OPTIONS");
    expect(sent[0]?.init.headers.get("origin")).toBe(ORIGIN);
    expect(res.headers.get("access-control-allow-origin")).toBe(ORIGIN);
    expect(res.headers.get("access-control-allow-methods")).toContain("POST");
    expect(res.headers.get("access-control-allow-headers")).toBe(
      "Content-Type",
    );
    expect(res.headers.get("access-control-max-age")).toBe("86400");
  });

  it("passes Go's refusal of an unknown origin through", async () => {
    answer = () => new Response(null, { status: 403 });

    const res = await OPTIONS(
      new Request("http://localhost/api/judge-interest", {
        method: "OPTIONS",
        headers: { origin: "https://hacklytics.io.evil.example" },
      }),
    );

    expect(res.status).toBe(403);
    expect(res.headers.get("access-control-allow-origin")).toBeNull();
  });
});
