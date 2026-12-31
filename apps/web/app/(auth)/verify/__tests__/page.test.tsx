// @vitest-environment jsdom
import type { Root } from "react-dom/client";
import * as React from "react";
import { act } from "react";
import { createRoot } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import VerifyPage from "../page";

Object.assign(globalThis, { React, IS_REACT_ACT_ENVIRONMENT: true });

const search = vi.hoisted(() => ({ value: "email=a%40b.co" }));
vi.mock("next/navigation", () => ({
  useSearchParams: () => new URLSearchParams(search.value),
}));
const signIn = vi.hoisted(() => vi.fn());
vi.mock("next-auth/react", () => ({ signIn }));

let root: Root;
let host: HTMLDivElement;

beforeEach(() => {
  search.value = "email=a%40b.co";
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
});

describe("verify page", () => {
  it("puts the cursor in the first digit box on arrival", async () => {
    await act(async () => root.render(React.createElement(VerifyPage)));

    const boxes = host.querySelectorAll("input");
    expect(boxes).toHaveLength(6);
    expect(document.activeElement).toBe(boxes[0]);
  });

  describe("the Paste code button", () => {
    const paste = async (readText: () => Promise<string>) => {
      const fetched = vi
        .fn()
        .mockResolvedValue({ json: async () => ({ error: "no" }) });
      vi.stubGlobal("fetch", fetched);
      vi.stubGlobal("navigator", { clipboard: { readText } });
      await act(async () => root.render(React.createElement(VerifyPage)));
      const button = [...host.querySelectorAll("button")].find(
        (b) => b.textContent?.trim() === "Paste code",
      );
      if (!button) throw new Error("No Paste code button");
      await act(async () => button.click());
      return fetched;
    };
    afterEach(() => vi.unstubAllGlobals());

    it("finds the code in a whole copied email and submits it", async () => {
      const fetched = await paste(
        async () =>
          "Enter it to sign in. It expires in 10 minutes.\n\n048213\n\n(c) 2026",
      );
      expect(JSON.parse(fetched.mock.calls[0]?.[1].body)).toEqual({
        code: "048213",
        email: "a@b.co",
      });
    });

    it("does not send digits that are not a code", async () => {
      const fetched = await paste(async () => "Call 404-555-1234");
      expect(fetched).not.toHaveBeenCalled();
    });

    it("says what to do when the clipboard is refused or holds no code", async () => {
      const fetched = await paste(async () => {
        throw new Error("denied");
      });
      expect(fetched).not.toHaveBeenCalled();
      expect(host.querySelector('[role="alert"]')?.textContent).toContain(
        "Copy the 6-digit code",
      );
    });
  });

  describe("after a matching code", () => {
    const finish = async (callbackUrl?: string, redirectUrl = "/dashboard") => {
      search.value = callbackUrl
        ? `email=a%40b.co&callbackUrl=${encodeURIComponent(callbackUrl)}`
        : "email=a%40b.co";
      const assign = vi.fn();
      vi.stubGlobal("location", { assign });
      vi.stubGlobal(
        "fetch",
        vi.fn().mockResolvedValue({
          json: async () => ({
            success: Boolean(1),
            redirectUrl,
          }),
        }),
      );
      vi.stubGlobal("navigator", {
        clipboard: { readText: async () => "048213" },
      });
      await act(async () => root.render(React.createElement(VerifyPage)));
      const paste = [...host.querySelectorAll("button")].find(
        (b) => b.textContent?.trim() === "Paste code",
      );
      if (!paste) throw new Error("No Paste code button");
      await act(async () => paste.click());
      return assign;
    };

    afterEach(() => vi.unstubAllGlobals());

    it("returns to a same-origin callback", async () => {
      expect(await finish("/docs")).toHaveBeenCalledWith("/docs");
    });

    it("ignores a callback that would leave this site", async () => {
      const assign = await finish("//evil.example");
      expect(assign).toHaveBeenCalledWith("/dashboard");
      expect(assign).not.toHaveBeenCalledWith("//evil.example");
    });

    it("ignores a server redirect that would leave this site", async () => {
      const assign = await finish(undefined, "https://evil.example");
      expect(assign).toHaveBeenCalledWith("/dashboard");
      expect(assign).not.toHaveBeenCalledWith("https://evil.example");
    });
  });

  describe("asking for a new code", () => {
    const resend = async (result: unknown) => {
      vi.useFakeTimers();
      signIn.mockReset().mockResolvedValue(result);
      await act(async () => root.render(React.createElement(VerifyPage)));
      // The server takes one code a minute; the button waits it out.
      await act(async () => vi.advanceTimersByTime(61_000));
      const button = [...host.querySelectorAll("button")].find(
        (b) => b.textContent?.trim() === "Resend code",
      );
      if (!button) throw new Error("The resend button never appeared");
      await act(async () => button.click());
    };

    it("shows the 'come back in an hour' popup when the mail account is out of quota", async () => {
      await resend({ ok: false, error: "EmailLimited", url: null });

      const dialog = document.querySelector('[role="dialog"]');
      expect(dialog?.textContent).toContain("Hey!");
      expect(dialog?.textContent).toContain("Come back in an hour, please.");
      expect(document.querySelector('[role="alert"]')).toBeNull();
    });

    it("keeps the ordinary message for any other failure", async () => {
      await resend({ ok: false, error: "Configuration", url: null });

      expect(document.querySelector('[role="dialog"]')).toBeNull();
      expect(document.querySelector('[role="alert"]')?.textContent).toMatch(
        /couldn't send a new code/,
      );
    });
  });
});
