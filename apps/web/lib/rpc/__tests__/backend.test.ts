import { Code, ConnectError, createClient } from "@connectrpc/connect";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import {
  backendUrl,
  createBackendTransport,
  INTERNAL_PREFIX,
  RPC_PREFIX,
  serviceHeaders,
} from "@query/contract/backend";
import { UserService } from "@query/contract/gen/query/v1/user_pb";

const METADATA = "http://metadata.google.internal/";

/** An identity token as the metadata server sends one: a JWT that says when it ends. */
const jwt = (expiresInMs: number, id = "a") =>
  `h.${Buffer.from(JSON.stringify({ exp: Math.floor((Date.now() + expiresInMs) / 1000), id })).toString("base64url")}.s`;

let fetched: { url: string; init?: RequestInit }[];
let answer: (url: string) => Response | Promise<Response>;

beforeEach(() => {
  vi.useFakeTimers({ toFake: ["Date"] });
  fetched = [];
  answer = () => new Response("{}");
  vi.spyOn(globalThis, "fetch").mockImplementation((async (
    url: string,
    init?: RequestInit,
  ) => {
    fetched.push({ url: String(url), init });
    return answer(String(url));
  }) as typeof fetch);
});
afterEach(() => {
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
});

/** The identity token a call to `audience` carries. */
const identityToken = async (audience: string) => {
  const header = (await serviceHeaders(audience))["x-serverless-authorization"];
  return header?.replace(/^Bearer /, "");
};

const metadataCalls = () =>
  fetched.filter(({ url }) => url.startsWith(METADATA));

describe("backendUrl", () => {
  it("is Go's address without a trailing slash", () => {
    vi.stubEnv("BACKEND_URL", "https://query-backend.example.run.app//");
    expect(backendUrl()).toBe("https://query-backend.example.run.app");
  });

  it("is nothing when it is unset or not an http address", () => {
    vi.stubEnv("BACKEND_URL", "");
    expect(backendUrl()).toBeUndefined();
    for (const bad of ["not a url", "file:///etc/passwd", "ftp://backend"]) {
      vi.stubEnv("BACKEND_URL", bad);
      expect(backendUrl()).toBeUndefined();
    }
  });
});

describe("identity token", () => {
  it("comes from the metadata server for the service's own origin", async () => {
    const token = jwt(3_600_000);
    answer = () => new Response(` ${token}\n`);

    expect(await identityToken("https://one.example")).toBe(token);

    expect(metadataCalls()).toHaveLength(1);
    expect(metadataCalls()[0]?.url).toBe(
      `${METADATA}computeMetadata/v1/instance/service-accounts/default/identity?audience=${encodeURIComponent("https://one.example")}`,
    );
    expect(metadataCalls()[0]?.init?.headers).toEqual({
      "Metadata-Flavor": "Google",
    });
  });

  it("is reused until five minutes before it expires", async () => {
    answer = () => new Response(jwt(3_600_000));
    const first = await identityToken("https://reuse.example");

    vi.advanceTimersByTime(54 * 60 * 1000);
    expect(await identityToken("https://reuse.example")).toBe(first);
    expect(metadataCalls()).toHaveLength(1);

    vi.advanceTimersByTime(2 * 60 * 1000);
    answer = () => new Response(jwt(3_600_000, "b"));
    expect(await identityToken("https://reuse.example")).not.toBe(first);
    expect(metadataCalls()).toHaveLength(2);
  });

  it("is asked for once by calls that arrive together", async () => {
    answer = () => new Response(jwt(3_600_000));

    const tokens = await Promise.all([
      identityToken("https://burst.example"),
      identityToken("https://burst.example"),
      identityToken("https://burst.example"),
    ]);

    expect(new Set(tokens).size).toBe(1);
    expect(metadataCalls()).toHaveLength(1);
  });

  it("is one per audience", async () => {
    answer = () => new Response(jwt(3_600_000));
    await identityToken("https://a.example");
    await identityToken("https://b.example");

    expect(metadataCalls()).toHaveLength(2);
  });

  it("is asked for again after the metadata server fails", async () => {
    answer = () => new Response("nope", { status: 500 });
    await expect(identityToken("https://down.example")).rejects.toMatchObject({
      code: Code.Unavailable,
    });

    answer = () => Promise.reject(new TypeError("fetch failed"));
    await expect(identityToken("https://down.example")).rejects.toMatchObject({
      code: Code.Unavailable,
    });

    answer = () => new Response(jwt(3_600_000));
    await expect(identityToken("https://down.example")).resolves.toMatch(
      /^h\./,
    );
  });

  it("is not kept when it does not say when it ends", async () => {
    answer = () => new Response("not-a-jwt");
    await identityToken("https://opaque.example");
    await identityToken("https://opaque.example");

    expect(metadataCalls()).toHaveLength(2);
  });
});

describe("serviceHeaders", () => {
  it("sends the token in X-Serverless-Authorization and X-Query-Caller-Token for an https address", async () => {
    const token = jwt(3_600_000);
    answer = () => new Response(token);

    expect(
      await serviceHeaders("https://query-backend.example.run.app"),
    ).toEqual({
      "x-serverless-authorization": `Bearer ${token}`,
      "x-query-caller-token": `Bearer ${token}`,
    });
  });

  it("sends none to a local http address and never asks the metadata server", async () => {
    expect(await serviceHeaders("http://localhost:18007")).toEqual({});
    expect(await serviceHeaders("http://backend.internal:8080")).toEqual({});
    expect(metadataCalls()).toEqual([]);
  });
});

describe("createBackendTransport", () => {
  const me = () =>
    new Response(
      JSON.stringify({ id: "u1", email: "ada@example.com", name: "Ada" }),
      {
        headers: { "content-type": "application/json" },
      },
    );

  it("calls a service under the prefix with the caller's identity", async () => {
    answer = me;
    const client = createClient(
      UserService,
      createBackendTransport({
        baseUrl: "http://localhost:18007",
        prefix: RPC_PREFIX,
        caller: () => ({
          session: "tok",
          judgeGuest: "guest",
          clientIp: "203.0.113.7",
        }),
      }),
    );

    const user = await client.me({});

    expect(user.email).toBe("ada@example.com");
    expect(fetched).toHaveLength(1);
    expect(fetched[0]?.url).toBe(
      "http://localhost:18007/rpc/query.v1.UserService/Me",
    );
    const headers = new Headers(fetched[0]?.init?.headers);
    expect(headers.get("x-query-session")).toBe("tok");
    expect(headers.get("x-query-judge-guest")).toBe("guest");
    expect(headers.get("x-query-client-ip")).toBe("203.0.113.7");
    expect(headers.get("x-serverless-authorization")).toBeNull();
    expect(fetched[0]?.init?.redirect).toBe("error");
  });

  it("reaches the internal services of an https address with the service token", async () => {
    // An address of its own: tokens are kept per address between tests.
    const token = jwt(3_600_000);
    answer = (url) => (url.startsWith(METADATA) ? new Response(token) : me());
    const client = createClient(
      UserService,
      createBackendTransport({
        baseUrl: "https://internal.example.run.app",
        prefix: INTERNAL_PREFIX,
      }),
    );

    await client.me({});

    const call = fetched.find(({ url }) => !url.startsWith(METADATA));
    expect(call?.url).toBe(
      "https://internal.example.run.app/internal/query.v1.UserService/Me",
    );
    const headers = new Headers(call?.init?.headers);
    expect(headers.get("x-serverless-authorization")).toBe(`Bearer ${token}`);
    expect(headers.get("x-query-session")).toBeNull();
  });

  it("fails with Unavailable and sends nothing when there is no address", async () => {
    const client = createClient(
      UserService,
      createBackendTransport({ baseUrl: undefined, prefix: RPC_PREFIX }),
    );

    const failure = await client.me({}).catch((error: unknown) => error);

    expect(ConnectError.from(failure).code).toBe(Code.Unavailable);
    expect(fetched).toEqual([]);
  });
});
