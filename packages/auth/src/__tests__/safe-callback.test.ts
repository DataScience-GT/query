import { describe, expect, it } from "vitest";

import { safeAuthRedirect, safeCallback } from "../safe-callback";

const BASE = "https://query.example";

describe("safeCallback", () => {
  it("keeps a same-origin path", () => {
    expect(safeCallback("/hacklytics")).toBe("/hacklytics");
    expect(safeCallback("/hackathons/123?tab=teams")).toBe(
      "/hackathons/123?tab=teams",
    );
    expect(safeCallback("/login?next=https://a//b")).toBe(
      "/login?next=https://a//b",
    );
  });

  it("rejects anything that is not a path", () => {
    expect(safeCallback(null)).toBeNull();
    expect(safeCallback(undefined)).toBeNull();
    expect(safeCallback("")).toBeNull();
    expect(safeCallback("https://evil.example")).toBeNull();
    expect(safeCallback("javascript:alert(1)")).toBeNull();
    expect(safeCallback("hacklytics")).toBeNull();
  });

  it("rejects protocol-relative URLs that start with a slash", () => {
    expect(safeCallback("//evil.example")).toBeNull();
    expect(safeCallback("//evil.example/path")).toBeNull();
    expect(safeCallback("/\\evil.example")).toBeNull();
    expect(safeCallback(" //evil.example")).toBeNull();
  });

  it.each(["/.//evil.example", "/x/..//evil.example", "/.\\/evil.example"])(
    "rejects %j, whose parsed path is protocol-relative",
    (value) => {
      expect(safeCallback(value)).toBeNull();
    },
  );

  it.each([
    "/\t/evil.example",
    "/\n/evil.example",
    "/\r/evil.example",
    "/\0/dashboard",
    "/\u007f/dashboard",
    "/\t\\evil.example",
  ])("rejects a control character hidden in %j", (value) => {
    expect(safeCallback(value)).toBeNull();
  });
});

describe("safeAuthRedirect", () => {
  it("keeps a same-origin path on this site", () => {
    expect(safeAuthRedirect("/docs#api", BASE)).toBe(`${BASE}/docs#api`);
    expect(safeAuthRedirect(`${BASE}/settings`, BASE)).toBe(`${BASE}/settings`);
  });

  it.each([
    "//evil.example",
    "/\\evil.example",
    "/\t/evil.example",
    "/.//evil.example",
    "https://evil.example/phish",
    "https://query.example.evil.example/",
    "javascript:alert(1)",
    "\\\\evil.example",
    " /dashboard",
  ])("sends %j back to this site instead of off it", (url) => {
    const next = safeAuthRedirect(url, BASE);
    expect(new URL(next, BASE).origin).toBe(BASE);
    expect(next).toBe(BASE);
  });

  it("refuses a same-origin URL whose path is protocol-relative", () => {
    expect(safeAuthRedirect(`${BASE}//evil.example`, BASE)).toBe(BASE);
  });

  it("refuses a same-origin URL that carries credentials", () => {
    expect(safeAuthRedirect("https://user@query.example/dashboard", BASE)).toBe(
      BASE,
    );
  });
});
