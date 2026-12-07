import { POST } from "@/app/api/rpc/[...path]/route";
import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { createConnectTransport } from "@connectrpc/connect-web";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { UserService } from "@query/contract/gen/query/v1/user_pb";

const GO = "http://localhost:18007";

type Sent = { url: string; headers: Headers };
let sent: Sent[];
let answer: () => Response;

beforeEach(() => {
  sent = [];
  answer = () =>
    new Response(
      JSON.stringify({ id: "u1", email: "ada@example.com", name: "Ada" }),
      {
        headers: { "content-type": "application/json" },
      },
    );
  vi.stubEnv("BACKEND_URL", GO);
  vi.stubEnv("NEXTAUTH_URL", "https://query.example");
  vi.spyOn(console, "log").mockImplementation(() => undefined);
  vi.spyOn(globalThis, "fetch").mockImplementation((async (
    url: string,
    init: RequestInit,
  ) => {
    sent.push({ url: String(url), headers: new Headers(init.headers) });
    return answer();
  }) as unknown as typeof fetch);
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
});

const call = (
  path: string[],
  init: {
    origin?: string;
    body?: BodyInit;
    headers?: Record<string, string>;
  } = {},
) =>
  POST(
    new Request(`http://localhost:13007/api/rpc/${path.join("/")}`, {
      method: "POST",
      body: init.body ?? "{}",
      headers: {
        "content-type": "application/json",
        ...(init.origin ? { origin: init.origin } : {}),
        ...init.headers,
      },
    }),
    { params: Promise.resolve({ path }) },
  );

const ME = ["query.v1.UserService", "Me"];

describe("POST /api/rpc", () => {
  it("answers a foreign Origin with 403 and never calls Go", async () => {
    for (const origin of [
      "https://evil.example",
      "https://query.example.evil.example",
      "null",
    ]) {
      const response = await call(ME, {
        origin,
        headers: { cookie: "__Secure-authjs.session-token=tok" },
      });

      expect(response.status, origin).toBe(403);
      expect(await response.json()).toEqual({
        code: "permission_denied",
        message: "Cross-origin mutation requests are not allowed",
      });
    }
    expect(sent).toEqual([]);
  });

  it("takes a call from the site's own origin, from the request's own origin and from no origin", async () => {
    for (const origin of [
      "https://query.example",
      "http://localhost:13007",
      undefined,
    ]) {
      const response = await call(ME, { origin });

      expect(response.status, String(origin)).toBe(200);
    }
    expect(sent).toHaveLength(3);
  });

  it("sends the call to the same path under /rpc with the session cookie as x-query-session", async () => {
    const response = await call(ME, {
      origin: "https://query.example",
      headers: { cookie: "theme=dark; __Secure-authjs.session-token=tok-123" },
    });

    expect(await response.json()).toEqual({
      id: "u1",
      email: "ada@example.com",
      name: "Ada",
    });
    expect(sent).toHaveLength(1);
    expect(sent[0]?.url).toBe(`${GO}/rpc/query.v1.UserService/Me`);
    expect(sent[0]?.headers.get("x-query-session")).toBe("tok-123");
    expect(sent[0]?.headers.get("cookie")).toBeNull();
    expect(sent[0]?.headers.get("content-type")).toBe("application/json");
  });

  it("sends an anonymous call when there is no cookie, and Go answers 401", async () => {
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

    const response = await call(ME);

    expect(response.status).toBe(401);
    expect(sent[0]?.headers.get("x-query-session")).toBeNull();
  });

  it("drops the x-query headers a browser sends", async () => {
    await call(ME, {
      headers: {
        "x-query-session": "stolen",
        "x-query-judge-guest": "stolen",
        "x-query-client-ip": "1.2.3.4",
      },
    });

    expect(sent[0]?.headers.get("x-query-session")).toBeNull();
    expect(sent[0]?.headers.get("x-query-judge-guest")).toBeNull();
    expect(sent[0]?.headers.get("x-query-client-ip")).toBe("unknown");
  });

  it("answers 413 for a body over 13 MiB and never calls Go", async () => {
    const response = await call(ME, { body: new Uint8Array(14 << 20) });

    expect(response.status).toBe(413);
    expect(sent).toEqual([]);
  });

  it("names only a Connect call under /rpc", async () => {
    for (const path of [
      ["..", "internal", "query.v1.SignInService", "ClaimPayments"],
      ["query.v1.UserService"],
      ["query.v1.UserService", "Me", "extra"],
      ["query.v1.UserService", "Me.json"],
      ["query.v1.UserService", ".."],
      ["query.v1.UserService/Me", "x"],
      ["other.v1.UserService", "Me"],
      ["query.v1.", "Me"],
      [""],
    ]) {
      const response = await call(path);

      expect(response.status, path.join("/")).toBe(404);
    }
    expect(sent).toEqual([]);
  });
});

describe("POST /api/rpc server-only calls", () => {
  it("answers 404 for ActivateRoomLink and never calls Go, so no page script can read a guest token", async () => {
    const response = await call(
      ["query.v1.JudgingDeskService", "ActivateRoomLink"],
      {
        body: JSON.stringify({ linkId: "x", sig: "y" }),
        origin: "https://query.example",
      },
    );

    expect(response.status).toBe(404);
    expect(sent).toEqual([]);
  });
});

describe("the browser's Connect client through /api/rpc", () => {
  it("reads Go's answer", async () => {
    const client = createClient(
      UserService,
      createConnectTransport({
        baseUrl: "http://localhost:13007/api/rpc",
        fetch: (url, init) =>
          POST(new Request(url, init), {
            params: Promise.resolve({
              path: String(url).split("/api/rpc/")[1]?.split("/") ?? [],
            }),
          }),
      }),
    );

    const user = await client.me({});

    expect(user.email).toBe("ada@example.com");
    expect(sent[0]?.url).toBe(`${GO}/rpc/query.v1.UserService/Me`);
    expect(sent[0]?.headers.get("connect-protocol-version")).toBe("1");
  });

  it("reads Go's refusal as a Connect error", async () => {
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
    const client = createClient(
      UserService,
      createConnectTransport({
        baseUrl: "http://localhost:13007/api/rpc",
        fetch: (url, init) =>
          POST(new Request(url, init), {
            params: Promise.resolve({
              path: String(url).split("/api/rpc/")[1]?.split("/") ?? [],
            }),
          }),
      }),
    );

    const failure = ConnectError.from(
      await client.me({}).catch((error: unknown) => error),
    );

    expect(failure.code).toBe(Code.Unauthenticated);
    expect(failure.rawMessage).toBe("Not authenticated");
  });
});
