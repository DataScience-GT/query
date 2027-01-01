// @vitest-environment jsdom
import { expect, it, vi } from "vitest";

import { SITE_ORIGIN } from "@query/core";

it("wakes the portal once, and only when someone reaches for it", async () => {
  const fetched = vi.fn(async () => undefined);
  vi.stubGlobal("fetch", fetched);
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
  hover("#apply span");
  expect(fetched).toHaveBeenCalledExactlyOnceWith(`${SITE_ORIGIN}/api/wake`, {
    mode: "no-cors",
    credentials: "omit",
    priority: "low",
  });
  vi.unstubAllGlobals();
});
