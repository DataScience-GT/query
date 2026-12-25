import * as React from "react";
import { QueryClient } from "@tanstack/react-query";
import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it, vi } from "vitest";

Object.assign(globalThis, { React });

const mocks = vi.hoisted(() => ({ session: true }));

// A fresh QueryClient per test stands in for a new request's cache.
let client = new QueryClient();
vi.mock("@/lib/rpc/server", () => ({
  hasSession: async () => mocks.session,
  getQueryClient: () => client,
}));
vi.mock("@/components/rpc/HydrateClient", () => ({
  HydrateClient: ({ children }: { children: React.ReactNode }) => (
    <div data-hydrated>{children}</div>
  ),
}));

const { PrefetchedPage } = await import("../PrefetchedPage");

const render = async (reads: () => void | Promise<void>) =>
  renderToStaticMarkup(await PrefetchedPage({ reads, children: <p>page</p> }));

beforeEach(() => {
  mocks.session = true;
  client = new QueryClient({ defaultOptions: { queries: { retry: false } } });
});

describe("PrefetchedPage", () => {
  it("runs the reads and hydrates the page for a signed-in visitor", async () => {
    const reads = vi.fn();
    expect(await render(reads)).toBe(
      '<div data-hydrated="true"><p>page</p></div>',
    );
    expect(reads).toHaveBeenCalledTimes(1);
  });

  it("renders the page as-is, reading nothing, with no session cookie", async () => {
    mocks.session = false;
    const reads = vi.fn();
    expect(await render(reads)).toBe("<p>page</p>");
    expect(reads).not.toHaveBeenCalled();
  });

  it("waits for a read the page started, so none is sent pending", async () => {
    let land: (value: string) => void = () => {};
    let sent = false;
    const rendered = render(() => {
      void client.prefetchQuery({
        queryKey: ["slow"],
        queryFn: () =>
          new Promise<string>((resolve) => {
            land = resolve;
          }),
      });
    }).then(() => {
      sent = true;
    });

    await new Promise((resolve) => setTimeout(resolve, 0));
    expect(sent).toBe(false);

    land("ok");
    await rendered;
    expect(client.getQueryData(["slow"])).toBe("ok");
  });

  it("keeps the page when a read it started fails", async () => {
    const html = await render(() => {
      void client.prefetchQuery({
        queryKey: ["broken"],
        queryFn: async () => {
          throw new Error("go down");
        },
      });
    });

    expect(html).toBe('<div data-hydrated="true"><p>page</p></div>');
  });

  it("keeps the page when the reads throw", async () => {
    expect(
      await render(async () => {
        throw new Error("go down");
      }),
    ).toBe('<div data-hydrated="true"><p>page</p></div>');
  });
});
