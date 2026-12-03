// @vitest-environment jsdom
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import type { Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const signIn = vi.hoisted(() => vi.fn());
vi.mock("next-auth/react", () => ({
  useSession: () => ({ status: "unauthenticated" }),
  signIn,
}));
vi.mock("next/navigation", () => ({
  useRouter: () => ({ push: vi.fn(), refresh: vi.fn() }),
}));

import LoginActions from "./LoginActions";

let root: Root;
let host: HTMLDivElement;

beforeEach(() => {
  signIn.mockReset();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
});

const button = (name: string) =>
  [...document.querySelectorAll("button")].find(
    (b) => b.textContent?.trim() === name,
  ) as HTMLButtonElement | undefined;

// React tracks the value itself, so a plain `.value =` is not seen as a change.
const type = (input: HTMLInputElement, value: string) => {
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!.call(
    input,
    value,
  );
  input.dispatchEvent(new Event("input", { bubbles: true }));
};

async function requestCode() {
  await act(async () =>
    root.render(
      <LoginActions callbackUrl={null} discord={false} inAppBrowser={false} />,
    ),
  );
  await act(async () => button("Email me a code")!.click());
  await act(async () =>
    type(document.getElementById("login-email") as HTMLInputElement, "a@b.co"),
  );
  await act(async () => button("Send code")!.click());
}

describe("asking for an emailed code", () => {
  it("shows the 'come back in an hour' popup, not an error, when the mail account is out of quota", async () => {
    signIn.mockResolvedValue({ ok: false, error: "EmailLimited", url: null });

    await requestCode();

    const dialog = document.querySelector('[role="dialog"]');
    expect(dialog?.textContent).toContain("Hey!");
    expect(dialog?.textContent).toContain("Come back in an hour, please.");
    // Nothing is wrong with the address, so nothing is said about it.
    expect(document.querySelector('[role="alert"]')).toBeNull();

    // Dismissing leaves the form usable for the next try.
    await act(async () => button("Let's roll")!.click());
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(button("Send code")?.disabled).toBe(false);
  });

  it("keeps the ordinary message, and no popup, for any other failure", async () => {
    signIn.mockResolvedValue({ ok: false, error: "Configuration", url: null });

    await requestCode();

    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(document.querySelector('[role="alert"]')?.textContent).toMatch(
      /couldn't send a code/,
    );
  });
});
