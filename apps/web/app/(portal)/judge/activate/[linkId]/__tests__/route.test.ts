import { NextRequest } from "next/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { GET } from "../route";

const set = vi.fn();
vi.mock("next/headers", () => ({ cookies: async () => ({ set }) }));
// Next's redirect throws to stop the route, so the mock does too.
vi.mock("next/navigation", () => ({
  redirect: (to: string) => {
    throw new Redirect(to);
  },
}));

class Redirect extends Error {
  constructor(readonly to: string) {
    super(to);
  }
}

const GO = "http://localhost:18029";
const LINK = "8c0e5f7a-0000-4000-8000-000000000001";
const HACKATHON = "8c0e5f7a-0000-4000-8000-000000000002";
const SIG = "c2ln";

type Sent = { url: string; body: Record<string, unknown>; headers: Headers };
let sent: Sent[];
let answer: () => Response;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });

beforeEach(() => {
  sent = [];
  set.mockReset();
  answer = () =>
    json({
      kind: "guest",
      hackathonId: HACKATHON,
      token: "raw",
      cookieMaxAgeSeconds: 43200,
    });
  vi.stubEnv("BACKEND_URL", GO);
  vi.stubEnv("NEXTAUTH_URL", "https://query.example");
  vi.spyOn(globalThis, "fetch").mockImplementation((async (
    url: string,
    init: RequestInit,
  ) => {
    sent.push({
      url: String(url),
      body: JSON.parse(
        init.body instanceof Uint8Array
          ? new TextDecoder().decode(init.body)
          : String(init.body ?? "{}"),
      ),
      headers: new Headers(init.headers),
    });
    return answer();
  }) as unknown as typeof fetch);
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
});

const call = (query = `?sig=${SIG}`, cookie = "", linkId = LINK) =>
  GET(
    new NextRequest(`https://query.example/judge/activate/${linkId}${query}`, {
      headers: { cookie, "x-forwarded-for": "203.0.113.9" },
    }),
    { params: Promise.resolve({ linkId }) },
  );

/** Where the route sent the browser, or the response it returned. */
const landed = async (...args: Parameters<typeof call>) => {
  try {
    return await call(...args);
  } catch (error) {
    if (error instanceof Redirect) return error.to;
    throw error;
  }
};

describe("GET /judge/activate/[linkId]", () => {
  it("asks Go as the person who scanned, with the guest cookie the browser holds", async () => {
    await landed(
      undefined,
      "__Secure-authjs.session-token=tok-1; query_judging_guest=held",
    );

    expect(sent).toHaveLength(1);
    expect(sent[0]?.url).toBe(
      `${GO}/rpc/query.v1.JudgingDeskService/ActivateRoomLink`,
    );
    expect(sent[0]?.body).toEqual({ linkId: LINK, sig: SIG });
    expect(sent[0]?.headers.get("x-query-session")).toBe("tok-1");
    expect(sent[0]?.headers.get("x-query-judge-guest")).toBe("held");
    expect(sent[0]?.headers.get("x-query-client-ip")).toBe("203.0.113.9");
  });

  it("starts a guest: sets the cookie for the session's whole life and goes to the guest desk", async () => {
    expect(await landed()).toBe(`/judge/guest/${HACKATHON}`);

    expect(set).toHaveBeenCalledWith("query_judging_guest", "raw", {
      httpOnly: true,
      secure: false,
      sameSite: "lax",
      path: "/",
      maxAge: 43200,
    });
  });

  it("marks the cookie secure in production", async () => {
    vi.stubEnv("NODE_ENV", "production");

    await landed();

    expect(set.mock.calls[0]?.[2]).toMatchObject({ secure: true });
  });

  it("leaves the cookie alone when the browser already holds a live session for this room", async () => {
    answer = () =>
      json({
        kind: "guest",
        hackathonId: HACKATHON,
        cookieMaxAgeSeconds: 43200,
      });

    expect(await landed()).toBe(`/judge/guest/${HACKATHON}`);

    expect(set).not.toHaveBeenCalled();
  });

  it("sends a member judge to their desk, with no cookie", async () => {
    answer = () =>
      json({
        kind: "member",
        hackathonId: HACKATHON,
        cookieMaxAgeSeconds: 43200,
      });

    expect(await landed()).toBe(`/judge/${HACKATHON}`);

    expect(set).not.toHaveBeenCalled();
  });

  it("sends a visitor with no session to sign in and back to this same link", async () => {
    answer = () =>
      json({ code: "unauthenticated", message: "Sign in to judge." }, 401);

    expect(await landed()).toBe(
      `/login?callbackUrl=${encodeURIComponent(`/judge/activate/${LINK}?sig=${SIG}`)}`,
    );

    expect(set).not.toHaveBeenCalled();
  });

  it("sends a dead link to the page that says so, with no cookie", async () => {
    answer = () => json({ kind: "invalid", cookieMaxAgeSeconds: 43200 });

    expect(await landed()).toBe("/judge/guest/invalid-link");

    expect(set).not.toHaveBeenCalled();
  });

  it("does not ask Go about a link with no signature or an id that is not a uuid", async () => {
    expect(await landed("")).toBe("/judge/guest/invalid-link");
    expect(await landed(`?sig=${SIG}`, "", "not-a-uuid")).toBe(
      "/judge/guest/invalid-link",
    );

    expect(sent).toEqual([]);
  });

  it("asks the visitor to scan again when Go cannot be reached", async () => {
    vi.stubEnv("BACKEND_URL", "");

    const response = await landed();

    expect(response).toBeInstanceOf(Response);
    expect((response as Response).status).toBe(503);
    expect(await (response as Response).text()).toBe(
      "Judging is unavailable right now. Scan the QR code again in a minute.",
    );
    expect(sent).toEqual([]);
  });

  it("does not hide an error that is not about Go being away", async () => {
    answer = () =>
      json({ code: "internal", message: "An unexpected error occurred" }, 500);

    await expect(call()).rejects.toThrow("An unexpected error occurred");
  });
});
