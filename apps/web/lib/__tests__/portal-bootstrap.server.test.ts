import * as React from "react";
import { createQueryOptions, useTransport } from "@connectrpc/connect-query";
import {
  dehydrate,
  QueryClient,
  QueryClientProvider,
} from "@tanstack/react-query";
import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it, vi } from "vitest";

import { UserService } from "@query/contract/gen/query/v1/user_pb";

Object.assign(globalThis, { React });

const mocks = vi.hoisted(() => ({
  hasSession: true,
  session: null as unknown,
  portal: vi.fn(),
  registrations: vi.fn(),
  me: vi.fn(),
}));

vi.mock("@query/auth", () => ({ auth: async () => mocks.session }));

// A fresh QueryClient per test stands in for a new render's cache.
let client = new QueryClient();
vi.mock("@/lib/rpc/server", async () => {
  const { addStaticKeyToTransport, createQueryOptions } =
    await import("@connectrpc/connect-query");
  const { TRANSPORT_KEY } = await import("@/lib/rpc/shared");
  const answers: Record<string, () => unknown> = {
    GetPortalContext: () => mocks.portal(),
    MyRegistrations: () => mocks.registrations(),
    Me: () => mocks.me(),
  };
  const answer = (name: string) => (answers[name] ?? (() => undefined))();
  // The transport answers from the mocks, so only the query key is real.
  const transport = addStaticKeyToTransport(
    {
      unary: async (method: { name: string }) => ({
        message: await answer(method.name),
      }),
    } as never,
    TRANSPORT_KEY,
  );
  const options = (method: never, input: unknown) =>
    createQueryOptions(method, input as never, { transport });
  return {
    hasSession: async () => mocks.hasSession,
    getQueryClient: () => client,
    load: (method: never, input: unknown) =>
      client.fetchQuery(options(method, input)),
    prefetch: (method: never, input: unknown) =>
      client.prefetchQuery(options(method, input)),
  };
});

const { loadPortalBootstrap } = await import("../portal-bootstrap.server");
const { RpcProvider } = await import("@/lib/rpc/client");

const signedIn = { user: { id: "u1", name: "Ada" }, expires: "2099-01-01" };
const guest = { isAdmin: false, isBugTester: false };

beforeEach(() => {
  client = new QueryClient();
  mocks.hasSession = true;
  mocks.session = signedIn;
  mocks.portal.mockReset().mockResolvedValue(guest);
  mocks.registrations.mockReset().mockResolvedValue({ items: [] });
  mocks.me.mockReset().mockResolvedValue({ id: "u1" });
});

describe("loadPortalBootstrap round trips", () => {
  it("starts the registrations read before the portal context settles", async () => {
    let settle: (value: unknown) => void = () => {};
    mocks.portal.mockReturnValue(
      new Promise((resolve) => {
        settle = resolve;
      }),
    );

    const loading = loadPortalBootstrap();
    await vi.waitFor(() => expect(mocks.portal).toHaveBeenCalled());
    await vi.waitFor(() =>
      expect(mocks.registrations).toHaveBeenCalledTimes(1),
    );

    settle(guest);
    await loading;
  });

  it("starts the profile read beside them and ignores its failure", async () => {
    mocks.me.mockRejectedValue(new Error("db down"));

    const result = await loadPortalBootstrap();
    expect(mocks.me).toHaveBeenCalledTimes(1);
    expect(result.navFailed).toBe(false);
  });

  it("leaves registrations out for staff and ignores a failure of the discarded read", async () => {
    mocks.portal.mockResolvedValue({ isAdmin: true, isBugTester: false });
    mocks.registrations.mockRejectedValue(new Error("not needed"));

    const result = await loadPortalBootstrap();
    expect(result.registrations).toBeUndefined();
    expect(result.navFailed).toBe(false);
  });

  it("hands the sidebar the registrations a hacker has", async () => {
    mocks.registrations.mockResolvedValue({ items: [{ id: "r1" }] });
    expect((await loadPortalBootstrap()).registrations).toEqual([{ id: "r1" }]);
  });
});

describe("loadPortalBootstrap navFailed", () => {
  it("is false when every read succeeds", async () => {
    expect((await loadPortalBootstrap()).navFailed).toBe(false);
  });

  it("is false, and reads nothing, for a visitor with no session cookie", async () => {
    mocks.hasSession = false;
    expect((await loadPortalBootstrap()).navFailed).toBe(false);
    expect(mocks.portal).not.toHaveBeenCalled();
  });

  it("is true when the session lookup throws", async () => {
    mocks.session = Promise.reject(new Error("db down"));
    expect((await loadPortalBootstrap()).navFailed).toBe(true);
  });

  it("is true when a session cookie finds no session", async () => {
    mocks.session = null;
    expect((await loadPortalBootstrap()).navFailed).toBe(true);
  });

  it("is true when the portal context read fails", async () => {
    mocks.portal.mockRejectedValue(new Error("db down"));
    expect((await loadPortalBootstrap()).navFailed).toBe(true);
  });

  it("is true when the registrations read fails", async () => {
    mocks.registrations.mockRejectedValue(new Error("db down"));
    expect((await loadPortalBootstrap()).navFailed).toBe(true);
  });

  it("tells a failed registrations read from having none", async () => {
    // The sidebar hides Hackathon for an empty list, never for a missing one.
    expect((await loadPortalBootstrap()).registrations).toEqual([]);

    client = new QueryClient();
    mocks.registrations.mockRejectedValue(new Error("db down"));
    expect((await loadPortalBootstrap()).registrations).toBeUndefined();
  });
});

describe("what the portal bootstrap prefetches", () => {
  it("lands under the key the browser's useQuery builds", async () => {
    await loadPortalBootstrap();

    const keys: (readonly unknown[])[] = [];
    function Probe() {
      keys.push(
        createQueryOptions(
          UserService.method.getPortalContext,
          {},
          { transport: useTransport() },
        ).queryKey,
      );
      return null;
    }
    renderToStaticMarkup(
      React.createElement(
        QueryClientProvider,
        { client: new QueryClient() },
        React.createElement(RpcProvider, null, React.createElement(Probe)),
      ),
    );

    const dehydrated = dehydrate(client).queries.map((q) => q.queryKey);
    expect(dehydrated).toContainEqual(keys[0]);
  });
});
