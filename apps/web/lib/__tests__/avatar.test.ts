import { describe, expect, it } from "vitest";
import {
  DEFAULT_AVATAR,
  isTrustedRemoteAvatar,
  safeAvatarSrc,
} from "../avatar";

describe("safeAvatarSrc", () => {
  it("falls back to the default avatar for empty values", () => {
    expect(safeAvatarSrc(undefined)).toBe(DEFAULT_AVATAR);
    expect(safeAvatarSrc(null)).toBe(DEFAULT_AVATAR);
    expect(safeAvatarSrc("")).toBe(DEFAULT_AVATAR);
    expect(safeAvatarSrc("   ")).toBe(DEFAULT_AVATAR);
  });

  it("allows the local default avatar and uploaded raster data URIs", () => {
    expect(safeAvatarSrc(DEFAULT_AVATAR)).toBe(DEFAULT_AVATAR);
    const webp = "data:image/webp;base64,UklGRh4AAABXRUJQVlA4TBEAAAAvAAAAAAfQ//73v/+BiOh/AAA=";
    expect(safeAvatarSrc(webp)).toBe(webp);
    expect(safeAvatarSrc("data:image/png;base64,iVBORw0KGgo=")).toBe(
      "data:image/png;base64,iVBORw0KGgo=",
    );
    expect(safeAvatarSrc("data:image/jpeg;base64,/9j/4AAQSkZJRg==")).toBe(
      "data:image/jpeg;base64,/9j/4AAQSkZJRg==",
    );
  });

  it("allows the link of an uploaded photo, and nothing else under /api", () => {
    const name = "bb82030dbc2bcaba-ABCDEFGHIJKLMNOPQRSTUVWXYZ";
    for (const type of ["jpg", "png", "webp"]) {
      expect(safeAvatarSrc(`/api/photo/${name}.${type}`)).toBe(
        `/api/photo/${name}.${type}`,
      );
    }
    for (const path of [
      "/api/photo/../resume/me",
      `/api/photo/${name}.svg`,
      `/api/photo/${name}.png?x=1`,
      `/api/photo/${name}.png/../../resume/me`,
      "/api/resume/me",
    ]) {
      expect(safeAvatarSrc(path)).toBe(DEFAULT_AVATAR);
    }
  });

  it("rejects SVG and malformed data URIs", () => {
    expect(safeAvatarSrc("data:image/svg+xml;base64,PHN2Zz48L3N2Zz4=")).toBe(
      DEFAULT_AVATAR,
    );
    expect(safeAvatarSrc("data:text/html;base64,PHNjcmlwdD4=")).toBe(
      DEFAULT_AVATAR,
    );
  });

  it("allows HTTPS URLs on trusted OAuth avatar hosts", () => {
    const google = "https://lh3.googleusercontent.com/a/ACg8ocK123=s96-c";
    const discord = "https://cdn.discordapp.com/avatars/123/abc.png";
    const github = "https://avatars.githubusercontent.com/u/12345?v=4";

    for (const url of [google, discord, github]) {
      expect(safeAvatarSrc(url)).toBe(url);
      expect(isTrustedRemoteAvatar(url)).toBeTruthy();
    }
  });

  it("rejects arbitrary external URLs, HTTP, credentials, ports and same-origin actions", () => {
    const rejected = [
      "https://attacker.example/tracker.png",
      "https://dsgt.org/judge/activate/00000000-0000-0000-0000-000000000001?sig=abc",
      "/judge/activate/00000000-0000-0000-0000-000000000001?sig=abc",
      "//attacker.example/a.png",
      "http://lh3.googleusercontent.com/a/photo",
      "https://user:pass@lh3.googleusercontent.com/a/photo",
      "https://lh3.googleusercontent.com:8443/a/photo",
      "https://doc-00-00-docs.googleusercontent.com/docs/securesc/abc",
      "https://lh3.googleusercontent.com.attacker.example/a.png",
      "https://lh3.googleusercontent.com/a\n/photo",
      "javascript:alert(1)",
    ];

    for (const url of rejected) {
      expect(safeAvatarSrc(url)).toBe(DEFAULT_AVATAR);
      expect(isTrustedRemoteAvatar(url)).toBe(false);
    }
  });
});
