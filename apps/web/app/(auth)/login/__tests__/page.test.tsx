import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

import LoginPage from "../page";

// The page is one page. Where the visitor came from decides where they land
// afterwards (callbackUrl), never what the page says.

Object.assign(globalThis, { React });

const mocks = vi.hoisted(() => ({
  discord: true,
  limited: Promise.resolve(false),
  passed: undefined as Promise<boolean> | undefined,
}));

vi.mock("@query/auth", () => ({
  auth: async () => null,
  discordLoginEnabled: () => mocks.discord,
  emailSignInLimited: () => mocks.limited,
}));
vi.mock("@/lib/rpc/server", () => ({ load: async () => ({}) }));
vi.mock("next/headers", () => ({
  headers: async () => new Headers({ "user-agent": "Mozilla/5.0" }),
}));
vi.mock("next/navigation", () => ({ redirect: () => undefined }));
vi.mock("../LoginActions", () => ({
  default: (props: {
    callbackUrl: string | null;
    discord: boolean;
    inAppBrowser: boolean;
    emailLimited: Promise<boolean>;
  }) => {
    mocks.passed = props.emailLimited;
    return (
      <div
        data-callback={props.callbackUrl ?? ""}
        data-discord={String(props.discord)}
        data-in-app={String(props.inAppBrowser)}
      />
    );
  },
}));

const render = async (callbackUrl?: string) =>
  renderToStaticMarkup(
    await LoginPage({ searchParams: Promise.resolve({ callbackUrl }) }),
  );

// The island's own props legitimately carry the destination; everything else
// has to match byte for byte.
const withoutDestination = (html: string) =>
  html.replace(/ data-callback="[^"]*"/, "");

describe("login page", () => {
  it("looks and reads the same for every callbackUrl", async () => {
    const plain = await render();
    for (const callbackUrl of [
      "/hackathons/hacklytics-digital-bloom",
      "/hacklytics",
      "/dashboard",
    ]) {
      expect(withoutDestination(await render(callbackUrl))).toBe(
        withoutDestination(plain),
      );
    }
  });

  it("has one heading and no hackathon variant", async () => {
    const html = await render("/hacklytics");
    expect(html).toMatch(/>Query<span[^>]*>\.<\/span><\/h1>/);
    expect(html).toContain("DS@GT");
    expect(html).toContain("No membership is needed to apply to a hackathon");
    expect(html).not.toContain("For hackers");
    expect(html).not.toContain(">Hacklytics</h1>");
    expect(html).not.toContain(">Hackathons</h1>");
  });

  it("still hands the destination to the sign-in buttons", async () => {
    const html = await render("/hackathons/hacklytics-digital-bloom");
    expect(html).toContain(
      'data-callback="/hackathons/hacklytics-digital-bloom"',
    );
  });

  it.each([
    "//evil.example",
    "/\\evil.example",
    "https://evil.example",
    "/\t/evil.example",
  ])(
    "drops an unsafe callbackUrl %j before the buttons see it",
    async (callbackUrl) => {
      const html = await render(callbackUrl);
      expect(html).toContain('data-callback=""');
      expect(html).not.toContain("evil.example");
    },
  );

  it("passes the server's Discord answer to the buttons", async () => {
    expect(await render()).toContain('data-discord="true"');
    mocks.discord = false;
    try {
      expect(await render()).toContain('data-discord="false"');
    } finally {
      mocks.discord = true;
    }
  });

  it("does not wait to hear whether email codes are paused", async () => {
    mocks.limited = new Promise(() => undefined);
    try {
      expect(await render()).toContain("data-discord");
      expect(mocks.passed).toBe(mocks.limited);
    } finally {
      mocks.limited = Promise.resolve(false);
    }
  });
});
