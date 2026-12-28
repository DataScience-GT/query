import { NextRequest } from "next/server";
import { describe, expect, it } from "vitest";

import { proxy } from "../../proxy";

const cacheControl = (path: string, dest: string) =>
  proxy(
    new NextRequest(`http://localhost${path}`, {
      headers: { "sec-fetch-dest": dest },
    }),
  ).headers.get("cache-control");

describe("proxy caching of public pages", () => {
  it("lets the CDN hold a page rendered per request, not the browser", () => {
    expect(cacheControl("/events", "document")).toBe(
      "public, max-age=0, s-maxage=300, must-revalidate",
    );
  });

  it("keeps that page's data out of every cache", () => {
    expect(cacheControl("/events", "empty")).toBe("private, no-store");
  });

  it("leaves a prerendered page and its data cacheable", () => {
    for (const dest of ["document", "empty"]) {
      expect(cacheControl("/team", dest)).toBe(
        "public, max-age=300, must-revalidate",
      );
    }
  });
});
