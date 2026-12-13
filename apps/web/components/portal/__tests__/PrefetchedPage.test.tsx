import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { beforeEach, describe, expect, it, vi } from "vitest";

Object.assign(globalThis, { React });

const mocks = vi.hoisted(() => ({ session: true }));

vi.mock("@/lib/rpc/server", () => ({
  hasSession: async () => mocks.session,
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

  it("keeps the page when the reads throw", async () => {
    expect(
      await render(async () => {
        throw new Error("go down");
      }),
    ).toBe('<div data-hydrated="true"><p>page</p></div>');
  });
});
