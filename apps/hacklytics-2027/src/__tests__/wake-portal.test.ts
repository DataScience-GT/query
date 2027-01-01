// @vitest-environment jsdom
import { expect, it, vi } from "vitest";

import { SITE_ORIGIN } from "@query/core";

it("wakes the portal on intent, at most every four minutes", async () => {
  const fetched = vi.fn(async () => undefined);
  vi.stubGlobal("fetch", fetched);
  vi.useFakeTimers({ toFake: ["Date"] });
  const wait = (minutes: number) =>
    vi.setSystemTime(Date.now() + minutes * 60_000);
  document.body.innerHTML = `
    <a id="out" href="https://example.com/">Elsewhere</a>
    <a id="apply" href="${SITE_ORIGIN}/hackathons/x"><span>Apply</span></a>`;
  const hover = (selector: string) =>
    document
      .querySelector(selector)
      ?.dispatchEvent(new Event("pointerover", { bubbles: true }));

  await import("../scripts/wake-portal");
  hover("#out");
  expect(fetched).not.toHaveBeenCalled();

  hover("#apply span");
  wait(3);
  hover("#apply span");
  expect(fetched).toHaveBeenCalledExactlyOnceWith(`${SITE_ORIGIN}/api/wake`, {
    mode: "no-cors",
    credentials: "omit",
    priority: "low",
  });

  wait(1);
  fetched.mockRejectedValueOnce(new Error("offline"));
  hover("#apply span");
  expect(fetched).toHaveBeenCalledTimes(2);

  // That one never got through, so the next hover asks again.
  await new Promise((done) => setTimeout(done));
  hover("#apply span");
  expect(fetched).toHaveBeenCalledTimes(3);

  vi.useRealTimers();
  vi.unstubAllGlobals();
});
