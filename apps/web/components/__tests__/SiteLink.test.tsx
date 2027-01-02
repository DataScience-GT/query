// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { expect, it, vi } from "vitest";

import { SiteLink } from "../PublicPage/parts";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

vi.mock("next/link", () => ({
  default: ({
    prefetch,
    ...props
  }: React.ComponentProps<"a"> & { prefetch?: boolean }) => (
    <a {...props} data-prefetch={String(prefetch)} />
  ),
}));

it.each(["/club/bootcamp", "/initiatives"])(
  "fetches %s ahead only once someone reaches for it",
  async (href) => {
    const host = document.body.appendChild(document.createElement("div"));
    const root = createRoot(host);
    await act(async () => root.render(<SiteLink href={href}>Join</SiteLink>));
    const link = host.querySelector("a");
    expect(link?.dataset.prefetch).toBe("false");
    await act(async () => {
      link?.dispatchEvent(new Event("focusin", { bubbles: true }));
    });
    expect(link?.dataset.prefetch).toBe("true");
    act(() => root.unmount());
    host.remove();
  },
);
