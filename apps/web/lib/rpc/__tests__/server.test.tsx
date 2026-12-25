import * as React from "react";
import { Code } from "@connectrpc/connect";
import {
  createQueryOptions,
  useQuery,
  useTransport,
} from "@connectrpc/connect-query";
import {
  dehydrate,
  hydrate,
  QueryClient,
  QueryClientProvider,
} from "@tanstack/react-query";
import { renderToStaticMarkup } from "react-dom/server";
import superjson from "superjson";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { UserService } from "@query/contract/gen/query/v1/user_pb";

// The root vitest config compiles JSX to React.createElement, and components
// written for Next's automatic runtime do not import React.
Object.assign(globalThis, { React });

const mocks = vi.hoisted(() => ({ requestHeaders: new Headers() }));

vi.mock("next/headers", () => ({
  headers: async () => mocks.requestHeaders,
}));

// React's `cache` memoizes for the length of one server render and is a
// pass-through anywhere else. A fresh `memo` stands in for a new render.
let memo = new Map<unknown, unknown>();
vi.mock("react", async (importOriginal) => {
  const actual = await importOriginal<typeof React>();
  const cache =
    <A extends unknown[], R>(fn: (...args: A) => R) =>
    (...args: A): R => {
      if (!memo.has(fn)) memo.set(fn, fn(...args));
      return memo.get(fn) as R;
    };
  return { ...actual, default: { ...actual, cache }, cache };
});

const { RpcHydrate, RpcProvider } = await import("../client");
const { getQueryClient, hasSession, load, prefetch } = await import("../server");
const { HydrateClient } = await import("@/components/rpc/HydrateClient");

const GO = "http://localhost:18007";
const me = UserService.method.me;

type Call = { url: string; headers: Headers; redirect?: string };
let calls: Call[];
let answer: () => Response;

const ada = () =>
  new Response(
    JSON.stringify({ id: "u1", email: "ada@example.com", name: "Ada" }),
    {
      headers: { "content-type": "application/json" },
    },
  );

beforeEach(() => {
  memo = new Map();
  calls = [];
  answer = ada;
  mocks.requestHeaders = new Headers({
    cookie: "theme=dark; __Secure-authjs.session-token=tok-123",
    "x-forwarded-for": "203.0.113.7, 34.8.0.1",
  });
  vi.stubEnv("BACKEND_URL", GO);
  vi.spyOn(console, "log").mockImplementation(() => undefined);
  vi.spyOn(globalThis, "fetch").mockImplementation((async (
    url: string,
    init: RequestInit,
  ) => {
    calls.push({
      url: String(url),
      headers: new Headers(init.headers),
      redirect: init.redirect,
    });
    return answer();
  }) as unknown as typeof fetch);
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
});

describe("the server's Connect client", () => {
  it("calls Go as the visitor whose request it is", async () => {
    const answered = await load(me, {});

    expect(answered.email).toBe("ada@example.com");
    expect(calls).toHaveLength(1);
    expect(calls[0]?.url).toBe(`${GO}/rpc/query.v1.UserService/Me`);
    expect(calls[0]?.headers.get("x-query-session")).toBe("tok-123");
    expect(calls[0]?.headers.get("x-query-client-ip")).toBe("203.0.113.7");
    expect(calls[0]?.headers.get("cookie")).toBeNull();
    expect(calls[0]?.redirect).toBe("error");
  });

  it("calls Go as nobody when the request has no session", async () => {
    mocks.requestHeaders = new Headers();

    await load(me, {});

    expect(calls[0]?.headers.get("x-query-session")).toBeNull();
  });

  it("reads one request's cookie for that request only", async () => {
    await load(me, {});
    memo = new Map();
    mocks.requestHeaders = new Headers({
      cookie: "__Secure-authjs.session-token=other",
    });
    await load(me, {});

    expect(calls.map((call) => call.headers.get("x-query-session"))).toEqual([
      "tok-123",
      "other",
    ]);
  });

  it("reads a query a page prefetched and loaded once", async () => {
    prefetch(me, {});
    await load(me, {});
    await load(me, {});

    expect(calls).toHaveLength(1);
  });

  it("rejects a load when Go refuses, and a prefetch does not", async () => {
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

    await expect(load(me, {})).rejects.toMatchObject({
      code: Code.Unauthenticated,
    });
    memo = new Map();
    await expect(prefetch(me, {})).resolves.toBeUndefined();
  });

  it("leaves a failed prefetch out of what it hands the browser", async () => {
    answer = () => new Response("{}", { status: 500 });
    await prefetch(me, {});

    expect(dehydrate(getQueryClient()).queries).toEqual([]);
  });

  it("leaves a read still in flight out of what it hands the browser", () => {
    void getQueryClient().prefetchQuery({
      queryKey: ["slow"],
      queryFn: () => new Promise<string>(() => {}),
    });

    expect(dehydrate(getQueryClient()).queries).toEqual([]);
  });

  it("fails with Unavailable and sends nothing when BACKEND_URL is not set", async () => {
    vi.stubEnv("BACKEND_URL", "");

    await expect(load(me, {})).rejects.toMatchObject({
      code: Code.Unavailable,
    });
    expect(calls).toEqual([]);
  });
});

describe("hasSession", () => {
  it("says whether the request carries an Auth.js session cookie", async () => {
    expect(await hasSession()).toBe(true);
    mocks.requestHeaders = new Headers({
      cookie: "__Secure-authjs.session-token=tok",
    });
    expect(await hasSession()).toBe(true);
    mocks.requestHeaders = new Headers({ cookie: "theme=dark" });
    expect(await hasSession()).toBe(false);
    mocks.requestHeaders = new Headers();
    expect(await hasSession()).toBe(false);
  });
});

describe("what the server prefetches reaches the browser's hook", () => {
  /** The key the browser's own hook builds, with the transport it finds in context. */
  function browserKey() {
    const keys: (readonly unknown[])[] = [];
    function Probe() {
      keys.push(
        createQueryOptions(me, {}, { transport: useTransport() }).queryKey,
      );
      return null;
    }
    renderToStaticMarkup(
      <QueryClientProvider client={new QueryClient()}>
        <RpcProvider>
          <Probe />
        </RpcProvider>
      </QueryClientProvider>,
    );
    return keys[0];
  }

  it("builds the same query key on the server and in the browser", async () => {
    await prefetch(me, {});

    const [query] = getQueryClient().getQueryCache().getAll();
    expect(query?.queryKey).toEqual(browserKey());
  });

  it("fills a client component's useQuery with no second call to Go", async () => {
    await prefetch(me, {});
    function Who() {
      const { data } = useQuery(me, {});
      return <p>{data?.email}</p>;
    }

    const html = renderToStaticMarkup(
      <QueryClientProvider
        client={
          new QueryClient({
            defaultOptions: { queries: { staleTime: 60_000 } },
          })
        }
      >
        <RpcProvider>
          <HydrateClient>
            <Who />
          </HydrateClient>
        </RpcProvider>
      </QueryClientProvider>,
    );

    expect(html).toBe("<p>ada@example.com</p>");
    expect(calls).toHaveLength(1);
  });

  it("carries a bigint, which a protobuf Timestamp holds, across the dehydrate and hydrate", async () => {
    const server = getQueryClient();
    const seconds = {
      $typeName: "google.protobuf.Timestamp",
      seconds: 1_796_040_000n,
      nanos: 0,
    };
    server.setQueryData(["when"], seconds);

    const state = dehydrate(server);
    const browser = new QueryClient();
    hydrate(browser, state, {
      defaultOptions: { deserializeData: superjson.deserialize },
    });

    expect(browser.getQueryData(["when"])).toEqual(seconds);
  });

  it("does not touch the state tRPC hydrates beside it", () => {
    const plain = { queries: [], mutations: [] };
    const html = renderToStaticMarkup(
      <QueryClientProvider client={new QueryClient()}>
        <RpcHydrate state={plain}>
          <p>ok</p>
        </RpcHydrate>
      </QueryClientProvider>,
    );

    expect(html).toBe("<p>ok</p>");
  });
});
