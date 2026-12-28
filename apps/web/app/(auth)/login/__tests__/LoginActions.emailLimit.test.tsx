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

import LoginActions from "../LoginActions";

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
  );

const press = async (name: string) => {
  const target = button(name);
  if (!target) throw new Error(`No "${name}" button on the page`);
  await act(async () => target.click());
};

// React tracks the value itself, so a plain `.value =` is not seen as a change.
const type = (input: HTMLInputElement, value: string) => {
  const setValue = Object.getOwnPropertyDescriptor(
    HTMLInputElement.prototype,
    "value",
  )?.set;
  setValue?.call(input, value);
  input.dispatchEvent(new Event("input", { bubbles: true }));
};

async function requestCode() {
  await act(async () =>
    root.render(
      <LoginActions callbackUrl={null} discord={false} inAppBrowser={false} />,
    ),
  );
  await press("Email me a code");
  await act(async () =>
    type(document.getElementById("login-email") as HTMLInputElement, "a@b.co"),
  );
  await press("Send code");
}

describe("asking for an emailed code", () => {
  it("offers a code until it hears that codes are paused", async () => {
    let answer: (limited: boolean) => void = () => undefined;
    const emailLimited = new Promise<boolean>((resolve) => {
      answer = resolve;
    });
    await act(async () =>
      root.render(
        <LoginActions
          callbackUrl={null}
          discord={false}
          inAppBrowser={false}
          emailLimited={emailLimited}
        />,
      ),
    );
    expect(button("Email me a code")).toBeDefined();

    await act(async () => answer(true));
    expect(button("Email me a code")).toBeUndefined();
    expect(document.body.textContent).toContain("Email codes are paused");
  });

  it("shows the 'come back in an hour' popup, not an error, when the mail account is out of quota", async () => {
    signIn.mockResolvedValue({ ok: false, error: "EmailLimited", url: null });

    await requestCode();

    const dialog = document.querySelector('[role="dialog"]');
    expect(dialog?.textContent).toContain("Hey!");
    expect(dialog?.textContent).toContain("Come back in an hour, please.");
    // Nothing is wrong with the address, so nothing is said about it.
    expect(document.querySelector('[role="alert"]')).toBeNull();

    // The email option is gone from the page, and stays gone after dismissing.
    await press("Let's roll");
    expect(document.querySelector('[role="dialog"]')).toBeNull();
    expect(document.getElementById("login-email")).toBeNull();
    expect(button("Email me a code")).toBeUndefined();
    expect(document.body.textContent).toContain(
      "Email codes are paused right now. Sign in with Google, or try again later.",
    );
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
