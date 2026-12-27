import { beforeEach, describe, expect, it, vi } from "vitest";
import type { NextRequest } from "next/server";

const state = vi.hoisted(() => ({
  allowed: true,
  busy: false,
  linkOnly: false,
  limited: false,
  ranFrom: null as string | null,
  posts: 0,
  cookie: null as string | null,
}));

vi.mock("@query/core/server", () => ({
  siteOrigin: () => "https://query.example",
}));

vi.mock("@query/auth", () => ({
  handlers: {
    GET: vi.fn(),
    POST: async () => {
      state.posts += 1;
      return new Response(JSON.stringify({ url: "https://query.example/verify" }), {
        status: 200,
        headers: state.cookie ? { "set-cookie": state.cookie } : undefined,
      });
    },
  },
  // The real one carries the client address to sendVerificationRequest and
  // reports whether a cap kept the code back.
  runCodeRequest: async (ip: string, handle: () => Promise<Response>) => {
    state.ranFrom = ip;
    return {
      response: await handle(),
      busy: state.busy,
      linkOnly: state.linkOnly,
      limited: state.limited,
    };
  },
}));

vi.mock("@query/auth/backend", () => ({
  authService: () => ({ checkRate: async () => ({ allowed: state.allowed }) }),
}));

const { POST } = await import("@/app/(portal)/api/auth/[...nextauth]/route");

const post = (path: string) =>
  POST({
    url: `https://query.example/api/auth/${path}`,
    headers: {
      get: (name: string) =>
        name.toLowerCase() === "x-forwarded-for" ? "203.0.113.7" : null,
    },
  } as unknown as NextRequest);

describe("POST /api/auth/signin/nodemailer", () => {
  beforeEach(() => {
    state.allowed = true;
    state.busy = false;
    state.linkOnly = false;
    state.limited = false;
    state.ranFrom = null;
    state.posts = 0;
  });

  it("passes a request through and runs it as the client's address", async () => {
    const res = await post("signin/nodemailer");

    expect(res.status).toBe(200);
    expect(state.ranFrom).toBe("203.0.113.7");
  });

  it("answers 429 with the sign-in error the page reads when a cap held the code back", async () => {
    state.busy = true;
    const res = await post("signin/nodemailer");

    expect(res.status).toBe(429);
    // next-auth/react reads `error` off the url it is given.
    const { url } = (await res.json()) as { url: string };
    expect(new URL(url).searchParams.get("error")).toBe("CodesBusy");
  });

  it("answers 429 with the error the page turns into the 'come back in an hour' popup when the mail account is out of quota", async () => {
    state.limited = true;
    const res = await post("signin/nodemailer");

    expect(res.status).toBe(429);
    const { url } = (await res.json()) as { url: string };
    // Its own error, not CodesBusy: that one points at other ways in.
    expect(new URL(url).searchParams.get("error")).toBe("EmailLimited");
  });

  it("tells the page a link went out instead of a code, so it does not wait for one", async () => {
    state.linkOnly = true;
    const res = await post("signin/nodemailer");

    expect(res.status).toBe(200);
    const { url } = (await res.json()) as { url: string };
    expect(new URL(url).searchParams.get("notice")).toBe("CodesPaused");
  });

  it("keeps what Auth.js set on the response when it swaps the body", async () => {
    state.linkOnly = true;
    state.cookie = "authjs.callback-url=abc; Path=/";
    const res = await post("signin/nodemailer");

    expect(res.headers.get("set-cookie")).toContain("authjs.callback-url=abc");
  });

  it("answers the same way when the rate limit refuses, without sending anything", async () => {
    state.allowed = false;
    const res = await post("signin/nodemailer");

    expect(res.status).toBe(429);
    const { url } = (await res.json()) as { url: string };
    expect(new URL(url).searchParams.get("error")).toBe("CodesBusy");
    expect(state.posts).toBe(0);
  });

  it("leaves every other sign-in request alone", async () => {
    state.allowed = false;
    state.busy = true;
    const res = await post("signin/discord");

    expect(res.status).toBe(200);
    expect(state.ranFrom).toBeNull();
  });
});

describe("POST /api/auth/signout", () => {
  it("expires the guest judge cookie only with the session cookie", async () => {
    state.cookie = "authjs.session-token=; Path=/; Max-Age=0; HttpOnly";
    const done = (await post("signout")).headers.getSetCookie();
    expect(done).toHaveLength(2);
    for (const cookie of done) expect(cookie).toContain("Max-Age=0");
    expect(done[1]).toMatch(/^query_judging_guest=;/);

    // A rejected sign-out leaves the session, so the guest cookie stays too.
    state.cookie = "authjs.csrf-token=abc; Path=/";
    const rejected = (await post("signout")).headers.getSetCookie();
    expect(rejected).toEqual([state.cookie]);
  });
});
