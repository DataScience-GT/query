import { NextRequest } from "next/server";
import { describe, expect, it } from "vitest";

import { config, proxy } from "../../proxy";

const cacheControl = (path: string, dest: string) =>
  proxy(
    new NextRequest(`http://localhost${path}`, {
      headers: { "sec-fetch-dest": dest },
    }),
  ).headers.get("cache-control");

describe("proxy caching of signed-in pages", () => {
  it.each(["/admin", "/dashboard", "/docs", "/settings", "/login"])(
    "keeps %s out of shared caches",
    (path) => {
      expect(cacheControl(path, "document")).toBe(
        "private, no-store, must-revalidate",
      );
    },
  );
});

describe("proxy security headers", () => {
  it("sets the headers that stop a page being framed or sniffed", () => {
    const headers = proxy(
      new NextRequest("http://localhost/events", {
        headers: { "sec-fetch-dest": "document" },
      }),
    ).headers;
    expect(headers.get("x-frame-options")).toBe("SAMEORIGIN");
    expect(headers.get("x-content-type-options")).toBe("nosniff");
  });

  it("answers a scanner probe with a cacheable 404 and no page render", async () => {
    const response = proxy(new NextRequest("http://localhost/.env"));
    expect(response.status).toBe(404);
    expect(response.headers.get("cache-control")).toBe("public, max-age=86400");
    expect(await response.text()).toBe("Not found");
  });
});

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

describe("proxy matcher", () => {
  it("leaves an uploaded photo's own caching alone", () => {
    const runs = (path: string) =>
      new RegExp(`^${config.matcher[0]}$`).test(path);
    expect(runs("/api/photo/a.png")).toBe(false);
    expect(runs("/settings")).toBe(true);
    expect(runs("/api/resume/me")).toBe(true);
  });
});
