import * as React from "react";
import { renderToStaticMarkup } from "react-dom/server";
import { describe, expect, it, vi } from "vitest";

Object.assign(globalThis, { React });

vi.mock("next-auth/react", () => ({
  useSession: () => ({ status: "unauthenticated" }),
  signIn: vi.fn(),
}));
vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: vi.fn(), refresh: vi.fn() }),
}));

import LoginActions from "../LoginActions";

const render = (discord: boolean) =>
  renderToStaticMarkup(
    <LoginActions callbackUrl={null} discord={discord} inAppBrowser={false} />,
  );

describe("LoginActions", () => {
  it("shows the Discord button only when the server registered it", () => {
    expect(render(true)).toContain("Continue with Discord");
    expect(render(false)).not.toContain("Continue with Discord");
    expect(render(true)).not.toContain("Continue with GitHub");
  });

  it("tells people who used GitHub how to get back in", () => {
    const html = render(true);
    expect(html).toContain("Used GitHub before?");
    expect(html).toContain("Google, Discord or an email code");
    expect(render(false)).toContain("Google or an email code");
  });
});

describe("LoginActions while email codes are paused", () => {
  const paused = (discord: boolean, inAppBrowser: boolean) => {
    const html = renderToStaticMarkup(
      <LoginActions
        callbackUrl={null}
        discord={discord}
        inAppBrowser={inAppBrowser}
        emailLimited
      />,
    );
    expect(html).not.toContain("Email me a code");
    expect(html).not.toContain("login-email");
    expect(html).not.toContain("Get a code by email");
    expect(html).not.toContain("an email code");
    return html;
  };

  it("points at Google and Discord", () => {
    const html = paused(true, false);
    expect(html).toContain(
      "Email codes are paused right now. Sign in with Google or Discord, or try again in about an hour.",
    );
    expect(html).toContain("Continue with Google");
  });

  it("names only Google without Discord", () => {
    const html = paused(false, false);
    expect(html).toContain(
      "Email codes are paused right now. Sign in with Google, or try again in about an hour.",
    );
    expect(html).not.toContain("Discord");
  });

  it("offers Discord in an in-app browser, and Safari or Chrome for Google", () => {
    const html = paused(true, true);
    expect(html).toContain(
      "Sign in with Discord, or try again in about an hour. For Google, open this page in Safari or Chrome.",
    );
    expect(html).not.toContain("Continue with Google");
  });

  it("sends an in-app browser without Discord to Safari or Chrome", () => {
    const html = paused(false, true);
    expect(html).toContain(
      "Open this page in Safari or Chrome to sign in with Google, or try again in about an hour.",
    );
    expect(html).not.toContain("Discord");
  });
});
