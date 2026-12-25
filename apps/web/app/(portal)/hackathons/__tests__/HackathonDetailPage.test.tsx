// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import {
  createAppQueryClient,
  createServerQueryClient,
} from "@/lib/query-client";
import { RpcHydrate } from "@/lib/rpc/client";
import { TRANSPORT_KEY } from "@/lib/rpc/shared";
import { Code, ConnectError, createRouterTransport } from "@connectrpc/connect";
import {
  addStaticKeyToTransport,
  createQueryOptions,
  TransportProvider,
} from "@connectrpc/connect-query";
import { dehydrate, QueryClientProvider } from "@tanstack/react-query";
import { createRoot } from "react-dom/client";
import { afterEach, describe, expect, it, vi } from "vitest";

import { HackathonService } from "@query/contract/gen/query/v1/hackathon_pb";

import HackathonDetailPage from "../[id]/HackathonDetailPage";

Object.assign(globalThis, { React });

vi.mock("next-auth/react", () => ({
  useSession: () => ({ status: "authenticated", data: { user: {} } }),
}));

vi.mock("next/navigation", () => ({
  useParams: () => ({ id: "nope-2099" }),
  useSearchParams: () => new URLSearchParams(),
}));

vi.mock("next/link", () => ({
  default: ({
    href,
    children,
  }: {
    href: string;
    children: React.ReactNode;
  }) => <a href={href}>{children}</a>,
}));

vi.mock("@/lib/use-login-redirect", () => ({ useLoginRedirect: () => {} }));

const transport = addStaticKeyToTransport(
  createRouterTransport(({ service }) => {
    service(HackathonService, {
      getById: () => {
        throw new ConnectError("Hackathon not found", Code.NotFound);
      },
    });
  }),
  TRANSPORT_KEY,
);

let root: Root;
let host: HTMLDivElement;

afterEach(() => {
  root.unmount();
  host.remove();
});

describe("an edition the server does not have", () => {
  // The server render starts the read, so the browser gets it still pending and
  // then rejected. The page has to leave the skeleton for "not found".
  it("says not found instead of staying on the skeleton", async () => {
    const server = createServerQueryClient();
    void server
      .fetchQuery(
        createQueryOptions(
          HackathonService.method.getById,
          { id: "nope-2099" },
          { transport },
        ),
      )
      .catch(() => {});

    const client = createAppQueryClient();
    client.setDefaultOptions({
      queries: { ...client.getDefaultOptions().queries, retryDelay: 0 },
    });

    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
    root.render(
      <QueryClientProvider client={client}>
        <TransportProvider transport={transport}>
          <RpcHydrate state={dehydrate(server)}>
            <HackathonDetailPage />
          </RpcHydrate>
        </TransportProvider>
      </QueryClientProvider>,
    );

    await vi.waitFor(
      () =>
        expect(host.querySelector("h1")?.textContent).toBe(
          "Hackathon not found",
        ),
      { timeout: 5000 },
    );
    expect(host.querySelector('[aria-label="Loading"]')).toBeNull();
    expect(host.querySelector('a[href="/hackathons"]')).not.toBeNull();
  });
});
