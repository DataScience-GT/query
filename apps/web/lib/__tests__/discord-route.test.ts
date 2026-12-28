import { Code, ConnectError } from "@connectrpc/connect";
import { NextRequest } from "next/server";
import { afterEach, describe, expect, it, vi } from "vitest";
import {
  backToPortal,
  failed,
  isLinkHome,
  returnedState,
  STATE_COOKIE,
  stateCookie,
} from "../discord-route";

const hackathon = { id: "8c0e5f7a-0000-4000-8000-000000000001", name: "Hacklytics: Digital Bloom" };
const locationOf = (response: Response) => new URL(response.headers.get("location") ?? "");
const where = (home?: Parameters<typeof backToPortal>[2]) => {
  const url = locationOf(backToPortal(hackathon, { discord: "linked" }, home));
  return `${url.pathname}${url.search}`;
};

describe("backToPortal", () => {
  it("returns each role to the page its Discord card lives on", () => {
    expect(where("judge")).toBe("/judge?discord=linked");
    expect(where("scan")).toBe("/scan?discord=linked");
    expect(where("volunteer")).toMatch(/^\/hackathons\/.+\/volunteer\?discord=linked$/);
    expect(where("hackathon")).toMatch(/^\/hackathons\/[^/]+\?tab=INFO&discord=linked$/);
  });

  it("goes to the dashboard when no edition is known", () => {
    expect(locationOf(backToPortal(null, { discord: "error" }, "volunteer")).pathname).toBe(
      "/dashboard",
    );
  });
});

describe("isLinkHome", () => {
  it("knows the four pages and nothing else", () => {
    for (const home of ["hackathon", "judge", "scan", "volunteer"]) {
      expect(isLinkHome(home)).toBe(true);
    }
    for (const home of [undefined, "", "admin", "Judge"]) expect(isLinkHome(home)).toBe(false);
  });
});

describe("returnedState", () => {
  const request = (state: string | null, cookie?: string) =>
    new NextRequest(
      `http://localhost/api/discord/callback${state === null ? "" : `?state=${state}`}`,
      { headers: cookie === undefined ? {} : { cookie: `${STATE_COOKIE}=${cookie}` } },
    );

  it("is the state when it is the one the browser was given", () => {
    expect(returnedState(request("abc.def", "abc.def"))).toBe("abc.def");
  });

  it("is empty when the cookie is missing, different, or there is no state at all", () => {
    expect(returnedState(request("abc.def"))).toBe("");
    expect(returnedState(request("abc.def", "xyz.def"))).toBe("");
    expect(returnedState(request(null, "abc.def"))).toBe("");
    expect(returnedState(request("", ""))).toBe("");
  });
});

describe("stateCookie", () => {
  afterEach(() => vi.unstubAllEnvs());

  it("is kept from scripts, for the callback only, and for as long as the state is good", () => {
    vi.stubEnv("NEXTAUTH_URL", "https://query.example");
    expect(stateCookie("abc.def")).toEqual({
      name: STATE_COOKIE,
      value: "abc.def",
      httpOnly: true,
      sameSite: "lax",
      secure: true,
      path: "/api/discord",
      maxAge: 600,
    });
  });

  it("is not secure on a local http site, where the browser would drop it", () => {
    vi.stubEnv("NEXTAUTH_URL", "http://localhost:13010");
    expect(stateCookie("x").secure).toBe(false);
  });
});

describe("failed", () => {
  const signedOut = () => new Response(null, { status: 302 }) as never;

  it("sends someone who is signed out to sign in", () => {
    expect(failed(new ConnectError("Not authenticated", Code.Unauthenticated), signedOut).status).toBe(302);
  });

  it("is not found when Discord is not set up", async () => {
    const response = failed(new ConnectError("Not available", Code.NotFound), signedOut);
    expect(response.status).toBe(404);
    expect(await response.json()).toEqual({ error: "Not available" });
  });

  it("tells anyone else it was a Discord error, on the dashboard", () => {
    for (const error of [
      new ConnectError("Backend unavailable.", Code.Unavailable),
      new ConnectError("boom", Code.Internal),
      new Error("network"),
    ]) {
      const url = locationOf(failed(error, signedOut));
      expect(`${url.pathname}${url.search}`).toBe("/dashboard?discord=error&reason=discord_error");
    }
  });
});
