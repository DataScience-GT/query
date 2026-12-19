// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { beforeEach, describe, expect, it, vi } from "vitest";

import PortalWrapper from "../PortalWrapper";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const mocks = vi.hoisted(() => ({ pathname: "/dashboard" }));

vi.mock("next/navigation", () => ({ usePathname: () => mocks.pathname }));

// The sidebar reads the session and the theme; the wrapper only has to mount it.
vi.mock("../PortalSidebar", () => ({ default: () => <nav /> }));

function shell(pathname: string) {
  mocks.pathname = pathname;
  const container = document.createElement("div");
  const root = createRoot(container);
  act(() =>
    root.render(
      <PortalWrapper sections={[]}>
        <main>page</main>
      </PortalWrapper>,
    ),
  );
  return {
    root: container.firstElementChild as HTMLElement,
    sidebar: container.querySelector("nav"),
  };
}

describe("PortalWrapper", () => {
  beforeEach(() => {
    mocks.pathname = "/dashboard";
  });

  it("keeps the portal look on a Hacklytics edition and its subpages", () => {
    for (const path of [
      "/hackathons/hacklytics-digital-bloom",
      "/hackathons/hacklytics-digital-bloom/checkin",
      "/hackathons/Hacklytics%3A%20Digital%20Bloom",
    ]) {
      const { root, sidebar } = shell(path);
      expect(root.className, path).not.toContain("hl-theme");
      expect(sidebar, path).not.toBeNull();
    }
  });

  it("still fills the screen with the portal ground", () => {
    const { root } = shell("/hackathons/hacklytics-digital-bloom");
    expect(root.className).toContain("min-h-screen");
    expect(root.className).toContain("bg-[var(--bg-primary)]");
    expect(root.textContent).toContain("page");
  });
});
