import { describe, expect, it } from "vitest";

import { currentMediaUrl } from "../stale-media";

const FILES = [
  "diya.3nd-mgmhr6-eg.jpeg",
  "aamogh.0.k2j4h5g6f7d8s.png",
  "logo.aaaa.png",
  "logo.bbbb.png",
];

describe("currentMediaUrl", () => {
  it("sends an earlier build's hash to this build's file", () => {
    // Taken from the CDN log: the old hash had a dot in it.
    expect(
      currentMediaUrl("/_next/static/media/diya.0.br8mxxcfk6q.jpeg", FILES),
    ).toBe("/_next/static/media/diya.3nd-mgmhr6-eg.jpeg");
    expect(currentMediaUrl("/_next/static/media/aamogh.zzzz.png", FILES)).toBe(
      "/_next/static/media/aamogh.0.k2j4h5g6f7d8s.png",
    );
  });

  it.each([
    ["a file this build has", "/_next/static/media/diya.3nd-mgmhr6-eg.jpeg"],
    ["a name two files share", "/_next/static/media/logo.cccc.png"],
    ["another type", "/_next/static/media/diya.0.br8mxxcfk6q.png"],
    ["an unknown name", "/_next/static/media/nobody.1234.jpeg"],
    ["a path outside media", "/images/diya.0.br8mxxcfk6q.jpeg"],
    ["a path that climbs", "/_next/static/media/../diya.1.jpeg"],
    ["a remote URL", "https://example.com/_next/static/media/diya.1.jpeg"],
  ])("leaves %s alone", (_, url) => {
    expect(currentMediaUrl(url, FILES)).toBeNull();
  });
});
