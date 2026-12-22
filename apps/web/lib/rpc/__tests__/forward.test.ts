import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { JUDGE_GUEST_COOKIE } from "@query/contract/headers";

import { callerOf, forward, isForeignOrigin, MAX_BODY_BYTES } from "../forward";

const METADATA = "http://metadata.google.internal/";
const GO = "http://localhost:18007";

type Sent = { url: string; init: RequestInit & { headers: Headers } };
let sent: Sent[];
let answer: (url: string) => Response | Promise<Response>;
let logged: string[];

const jwt = () =>
  `h.${Buffer.from(JSON.stringify({ exp: Math.floor(Date.now() / 1000) + 3600 })).toString("base64url")}.s`;

beforeEach(() => {
  sent = [];
  logged = [];
  answer = () =>
    new Response("{}", { headers: { "content-type": "application/json" } });
  vi.stubEnv("BACKEND_URL", GO);
  vi.stubEnv("NEXTAUTH_URL", "https://query.example");
  vi.spyOn(console, "log").mockImplementation(() => undefined);
  vi.spyOn(console, "error").mockImplementation((line: string) => {
    logged.push(line);
  });
  vi.spyOn(globalThis, "fetch").mockImplementation((async (
    url: string,
    init: Sent["init"],
  ) => {
    if (String(url).startsWith(METADATA)) return new Response(jwt());
    sent.push({
      url: String(url),
      init: { ...init, headers: new Headers(init.headers) },
    });
    return answer(String(url));
  }) as unknown as typeof fetch);
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
});

function request(
  init: RequestInit & { headers?: Record<string, string> } = {},
  url = "https://query.example/api/rpc/x",
) {
  return new Request(url, {
    method: "POST",
    body: "{}",
    ...init,
    headers: { "content-type": "application/json", ...init.headers },
  });
}

const sentBody = (call?: Sent) =>
  new Response(call?.init.body as BodyInit).text();

describe("who a request is from", () => {
  it("reads the session from the cookie name the site's scheme picks", () => {
    const both =
      "theme=dark; __Secure-authjs.session-token=secure; authjs.session-token=plain";
    expect(callerOf(new Headers({ cookie: both })).session).toBe("secure");
    vi.stubEnv("NEXTAUTH_URL", "http://localhost:3000");
    expect(callerOf(new Headers({ cookie: both })).session).toBe("plain");
    expect(
      callerOf(new Headers({ cookie: "theme=dark" })).session,
    ).toBeUndefined();
    expect(callerOf(new Headers()).session).toBeUndefined();
  });

  it("ignores the plain cookie on https and the secure one on http", () => {
    expect(
      callerOf(new Headers({ cookie: "authjs.session-token=plain" })).session,
    ).toBeUndefined();
    vi.stubEnv("NEXTAUTH_URL", "http://localhost:3000");
    expect(
      callerOf(new Headers({ cookie: "__Secure-authjs.session-token=secure" }))
        .session,
    ).toBeUndefined();
  });

  it("reads the judging guest cookie and decodes it", () => {
    expect(
      callerOf(new Headers({ cookie: "query_judging_guest=a%2Bb" })).judgeGuest,
    ).toBe("a+b");
    expect(
      callerOf(new Headers({ cookie: "query_judging_guest=%E0%A4%A" }))
        .judgeGuest,
    ).toBeUndefined();
  });

  it("takes the client address from the right-hand end of X-Forwarded-For", () => {
    expect(
      callerOf(
        new Headers({
          "x-forwarded-for": "198.51.100.9, 203.0.113.7, 34.8.0.1",
        }),
      ).clientIp,
    ).toBe("203.0.113.7");
    expect(callerOf(new Headers()).clientIp).toBe("unknown");
  });
});

describe("isForeignOrigin", () => {
  const from = (origin?: string) =>
    new Request("http://localhost:3000/api/rpc/x", {
      method: "POST",
      headers: origin ? { origin } : {},
    });

  it("accepts the site's own origin, the request's own origin and no origin at all", () => {
    expect(isForeignOrigin(from("https://query.example"))).toBe(false);
    expect(isForeignOrigin(from("http://localhost:3000"))).toBe(false);
    expect(isForeignOrigin(from())).toBe(false);
  });

  it("refuses any other origin", () => {
    expect(isForeignOrigin(from("https://evil.example"))).toBe(true);
    expect(isForeignOrigin(from("https://query.example.evil.example"))).toBe(
      true,
    );
    expect(isForeignOrigin(from("null"))).toBe(true);
  });
});

describe("forward", () => {
  it("sends the session cookie to Go as x-query-session and keeps the cookie here", async () => {
    await forward(
      request({
        headers: {
          cookie: "theme=dark; __Secure-authjs.session-token=tok-123",
          authorization: "Bearer browser",
        },
      }),
      "/rpc/query.v1.UserService/Me",
    );

    expect(sent).toHaveLength(1);
    expect(sent[0]?.url).toBe(`${GO}/rpc/query.v1.UserService/Me`);
    const headers = sent[0]?.init.headers;
    expect(headers?.get("x-query-session")).toBe("tok-123");
    expect(headers?.get("cookie")).toBeNull();
    expect(headers?.get("authorization")).toBeNull();
  });

  it("sends no session to Go for the plain cookie when the site is https", async () => {
    await forward(
      request({ headers: { cookie: "authjs.session-token=planted" } }),
      "/rpc/x",
    );

    expect(sent[0]?.init.headers.get("x-query-session")).toBeNull();
  });

  it("sends the judging guest cookie and the client address too", async () => {
    await forward(
      request({
        headers: {
          cookie: "query_judging_guest=guest-1",
          "x-forwarded-for": "203.0.113.7, 34.8.0.1",
        },
      }),
      "/rpc/x",
    );

    const headers = sent[0]?.init.headers;
    expect(headers?.get("x-query-judge-guest")).toBe("guest-1");
    expect(headers?.get("x-query-client-ip")).toBe("203.0.113.7");
  });

  it("sends no session for a visitor who has none", async () => {
    await forward(request(), "/rpc/x");

    expect(sent[0]?.init.headers.get("x-query-session")).toBeNull();
    expect(sent[0]?.init.headers.get("x-query-judge-guest")).toBeNull();
  });

  it("drops every x-query header the browser sent", async () => {
    await forward(
      request({
        headers: {
          "x-query-session": "stolen",
          "x-query-judge-guest": "stolen",
          "x-query-client-ip": "1.2.3.4",
          "x-query-other": "x",
          cookie: "__Secure-authjs.session-token=real",
        },
      }),
      "/rpc/x",
      { headers: ["content-type", "x-query-session", "x-query-other"] },
    );

    const headers = sent[0]?.init.headers;
    expect(headers?.get("x-query-session")).toBe("real");
    expect(headers?.get("x-query-judge-guest")).toBeNull();
    expect(headers?.get("x-query-client-ip")).toBe("unknown");
    expect(headers?.get("x-query-other")).toBeNull();
  });

  it("sends only the headers it is told to", async () => {
    await forward(
      request({
        headers: {
          authorization: "Bearer abc",
          "x-anything": "1",
          "user-agent": "curl",
        },
      }),
      "/metrics",
      { headers: ["content-type", "authorization"] },
    );

    const headers = sent[0]?.init.headers;
    expect(headers?.get("authorization")).toBe("Bearer abc");
    expect(headers?.get("content-type")).toBe("application/json");
    expect(headers?.get("x-anything")).toBeNull();
    expect(headers?.get("user-agent")).toBeNull();
  });

  it("keeps the raw body and the method", async () => {
    const raw = '{ "id" : "evt_1",\n  "name": "Zoë   ✓"  }';

    await forward(request({ body: raw }), "/csp-report");

    expect(sent[0]?.init.method).toBe("POST");
    expect(await sentBody(sent[0])).toBe(raw);
  });

  it("sends binary bodies byte for byte", async () => {
    const bytes = new Uint8Array([0, 255, 128, 10, 13, 0x25, 0x50, 0x44, 0x46]);

    await forward(
      request({ body: bytes, headers: { "content-type": "application/pdf" } }),
      "/files/resume",
    );

    expect(
      new Uint8Array(
        await new Response(sent[0]?.init.body as BodyInit).arrayBuffer(),
      ),
    ).toEqual(bytes);
  });

  it("sends a GET with no body and the query string", async () => {
    await forward(
      new Request(
        "https://query.example/api/resume-book?year=2027&team=a%20b",
        { method: "GET" },
      ),
      "/files/resume-book",
    );

    expect(sent[0]?.url).toBe(`${GO}/files/resume-book?year=2027&team=a%20b`);
    expect(sent[0]?.init.method).toBe("GET");
    expect(sent[0]?.init.body ?? null).toBeNull();
  });

  it("sends a DELETE", async () => {
    await forward(
      new Request("https://query.example/api/resume", { method: "DELETE" }),
      "/files/resume",
    );

    expect(sent[0]?.init.method).toBe("DELETE");
  });

  it("refuses a body of 14 MiB with 413 and never calls Go", async () => {
    const big = new Uint8Array(14 << 20);

    const response = await forward(request({ body: big }), "/rpc/x");

    expect(response.status).toBe(413);
    expect(await response.json()).toEqual({
      code: "resource_exhausted",
      message: "Request too large.",
    });
    expect(sent).toEqual([]);
  });

  it("refuses a chunked body that grows past the cap, whatever it declared", async () => {
    const chunk = new Uint8Array(1 << 20);
    let chunks = 0;
    const body = new ReadableStream<Uint8Array>({
      pull(controller) {
        chunks += 1;
        controller.enqueue(chunk);
        if (chunks > 20) controller.close();
      },
    });

    const response = await forward(
      request({ body, duplex: "half" } as Parameters<typeof request>[0]),
      "/rpc/x",
    );

    expect(response.status).toBe(413);
    expect(chunks).toBeLessThan(20);
    expect(sent).toEqual([]);
  });

  it("takes a body of exactly the cap", async () => {
    const response = await forward(
      request({ body: new Uint8Array(MAX_BODY_BYTES) }),
      "/rpc/x",
    );

    expect(response.status).toBe(200);
    expect(sent).toHaveLength(1);
  });

  it("takes a larger body when the route says how large", async () => {
    const big = new Uint8Array(14 << 20);

    const ok = await forward(request({ body: big }), "/files/x", {
      maxBodyBytes: 20 << 20,
    });
    const tooBig = await forward(
      request({ body: new Uint8Array((20 << 20) + 1) }),
      "/files/x",
      { maxBodyBytes: 20 << 20 },
    );

    expect(ok.status).toBe(200);
    expect(tooBig.status).toBe(413);
    expect(sent).toHaveLength(1);
  });

  it("refuses a large upload with no session before reading its body, and leaves small and signed-in ones alone", async () => {
    const big = (headers: Record<string, string> = {}) =>
      request({
        body: new Uint8Array(2 << 20),
        headers: { "content-length": String(2 << 20), ...headers },
      });
    const opts = { requireSessionAbove: 1 << 20 };

    const anonymous = big();
    const refused = await forward(anonymous, "/rpc/x", opts);
    expect(refused.status).toBe(401);
    expect(anonymous.bodyUsed).toBe(false);
    expect(sent).toEqual([]);

    // No declared length (chunked): refused only where every body needs a
    // sign-in; elsewhere the read cap bounds it.
    const chunked = () => request({ body: new Uint8Array(10) });
    expect((await forward(chunked(), "/rpc/x", opts)).status).toBe(200);
    expect(
      (await forward(chunked(), "/rpc/x", { requireSessionAbove: 0 })).status,
    ).toBe(401);

    const small = await forward(
      request({ headers: { "content-length": "2" } }),
      "/rpc/x",
      opts,
    );
    const signedIn = await forward(
      big({ cookie: "__Secure-authjs.session-token=tok" }),
      "/rpc/x",
      opts,
    );
    const guest = await forward(
      big({ cookie: `${JUDGE_GUEST_COOKIE}=g` }),
      "/rpc/x",
      opts,
    );
    expect([small.status, signedIn.status, guest.status]).toEqual([
      200, 200, 200,
    ]);
  });

  it("never follows a redirect with the credentials on the request", async () => {
    await forward(request(), "/rpc/x");

    expect(sent[0]?.init.redirect).toBe("error");
  });

  it("answers with Go's status, body and the headers meant for the browser", async () => {
    answer = () =>
      new Response("%PDF-1.7", {
        status: 200,
        headers: {
          "content-type": "application/pdf",
          "content-disposition": 'attachment; filename="resume.pdf"',
          "cache-control": "private, max-age=60",
          "set-cookie": "a=b",
          server: "Google Frontend",
          "x-powered-by": "go",
        },
      });

    const response = await forward(request(), "/files/resume");

    expect(response.status).toBe(200);
    expect(await response.text()).toBe("%PDF-1.7");
    expect(response.headers.get("content-type")).toBe("application/pdf");
    expect(response.headers.get("content-disposition")).toBe(
      'attachment; filename="resume.pdf"',
    );
    expect(response.headers.get("cache-control")).toBe("private, max-age=60");
    expect(response.headers.get("set-cookie")).toBeNull();
    expect(response.headers.get("server")).toBeNull();
    expect(response.headers.get("x-powered-by")).toBeNull();
  });

  it("answers no-store when Go says nothing about caching", async () => {
    const response = await forward(request(), "/rpc/x");

    expect(response.headers.get("cache-control")).toBe("no-store");
  });

  it("passes Go's own refusals through", async () => {
    answer = () =>
      new Response(
        JSON.stringify({
          code: "unauthenticated",
          message: "Not authenticated",
        }),
        {
          status: 401,
          headers: { "content-type": "application/json" },
        },
      );

    const response = await forward(request(), "/rpc/x");

    expect(response.status).toBe(401);
    expect(await response.json()).toEqual({
      code: "unauthenticated",
      message: "Not authenticated",
    });
  });

  it("does not show the browser a Cloud Run IAM error page", async () => {
    for (const status of [401, 403]) {
      answer = () =>
        new Response("<html>Your client does not have permission</html>", {
          status,
          headers: { "content-type": "text/html; charset=UTF-8" },
        });

      const response = await forward(request(), "/rpc/x");

      expect(response.status).toBe(503);
      expect(await response.json()).toEqual({
        code: "unavailable",
        message: "Backend unavailable.",
      });
    }
  });

  it("answers 503 and calls nothing when BACKEND_URL is not set", async () => {
    vi.stubEnv("BACKEND_URL", "");

    const response = await forward(request(), "/rpc/x");

    expect(response.status).toBe(503);
    expect(sent).toEqual([]);
  });

  it("answers 503 when Go cannot be reached, and logs the failure's name, not its address", async () => {
    answer = () => Promise.reject(new TypeError(`connect ECONNREFUSED ${GO}`));

    const response = await forward(request(), "/rpc/x");

    expect(response.status).toBe(503);
    expect(logged).toHaveLength(1);
    expect(JSON.parse(logged[0] ?? "")).toEqual({
      level: "error",
      event: "rpc.proxy",
      error: "TypeError",
    });
  });

  it("logs nothing when the visitor leaves before Go answers", async () => {
    const visitor = new AbortController();
    answer = () => {
      visitor.abort();
      return Promise.reject(visitor.signal.reason);
    };
    const res = await forward(request({ signal: visitor.signal }), "/x");

    expect(res.status).toBe(503);
    expect(logged).toEqual([]);
  });

  it("still logs a failure of ours when the visitor has left too", async () => {
    const visitor = new AbortController();
    answer = () => {
      visitor.abort();
      return Promise.reject(new TypeError("fetch failed"));
    };
    await forward(request({ signal: visitor.signal }), "/x");

    expect(logged).toHaveLength(1);
  });

  it("answers 504 when Go takes too long", async () => {
    answer = () =>
      Promise.reject(new DOMException("timed out", "TimeoutError"));

    const response = await forward(request(), "/rpc/x");

    expect(response.status).toBe(504);
    expect(await response.json()).toEqual({
      code: "deadline_exceeded",
      message: "Backend timed out.",
    });
  });

  describe("for an https address", () => {
    beforeEach(() =>
      vi.stubEnv("BACKEND_URL", "https://forward-iam.example.run.app"),
    );

    it("sends an identity token in X-Serverless-Authorization and keeps the caller's Authorization", async () => {
      await forward(
        request({ headers: { authorization: "Bearer cron-secret" } }),
        "/cron/application-reminders",
        { headers: ["authorization"] },
      );

      const headers = sent[0]?.init.headers;
      expect(headers?.get("x-serverless-authorization")).toMatch(/^Bearer h\./);
      expect(headers?.get("authorization")).toBe("Bearer cron-secret");
    });

    it("ignores an X-Serverless-Authorization the browser sent", async () => {
      await forward(
        request({ headers: { "x-serverless-authorization": "Bearer forged" } }),
        "/rpc/x",
        { headers: ["content-type", "x-serverless-authorization"] },
      );

      expect(sent[0]?.init.headers.get("x-serverless-authorization")).toMatch(
        /^Bearer h\./,
      );
    });

    it("ignores an X-Query-Caller-Token the browser sent", async () => {
      await forward(
        request({ headers: { "x-query-caller-token": "Bearer forged" } }),
        "/rpc/x",
        { headers: ["content-type", "x-query-caller-token"] },
      );

      expect(sent[0]?.init.headers.get("x-query-caller-token")).toMatch(
        /^Bearer h\./,
      );
    });

    it("answers 503 and calls nothing when the metadata server fails", async () => {
      vi.stubEnv("BACKEND_URL", "https://forward-no-metadata.example.run.app");
      vi.mocked(fetch).mockImplementationOnce(() =>
        Promise.resolve(new Response("", { status: 500 })),
      );

      const response = await forward(request(), "/rpc/x");

      expect(response.status).toBe(503);
      expect(sent).toEqual([]);
    });
  });

  it("sends no identity token to a local address", async () => {
    await forward(request(), "/rpc/x");

    expect(sent[0]?.init.headers.get("x-serverless-authorization")).toBeNull();
    expect(
      vi
        .mocked(fetch)
        .mock.calls.every(([url]) => !String(url).startsWith(METADATA)),
    ).toBe(true);
  });
});
