import { NextRequest } from "next/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { GET } from "../route";

const GO = "http://localhost:18010";
const STATE = "eyJ1IjoidSJ9.sig";
const HACKATHON = { id: "8c0e5f7a-0000-4000-8000-000000000001", name: "Hacklytics: Digital Bloom" };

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
  answer = () => json({ ok: true, then: "portal", hackathon: HACKATHON, home: "hackathon", username: "ada" });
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

const call = (
  query = `?code=c0de&state=${STATE}`,
  cookie = `__Secure-authjs.session-token=tok-1; discord_link_state=${STATE}`,
) =>
  GET(
    new NextRequest(`https://query.example/api/discord/callback${query}`, {
      headers: { cookie },
    }),
  );

const where = (response: Response) => {
  const url = new URL(response.headers.get("location") ?? "");
  return `${url.pathname}${url.search}`;
};

describe("GET /api/discord/callback", () => {
  it("hands Go the code and the state, as the person who made the request", async () => {
    await call();

    expect(sent).toHaveLength(1);
    expect(sent[0]?.url).toBe(`${GO}/rpc/query.v1.DiscordService/CompleteLink`);
    expect(sent[0]?.headers.get("x-query-session")).toBe("tok-1");
    expect(sent[0]?.body).toEqual({ state: STATE, code: "c0de" });
  });

  it("sends a hacker back to the hackathon page, and each other role to its own page", async () => {
    expect(where(await call())).toMatch(/^\/hackathons\/[^/]+\?tab=INFO&discord=linked$/);
    for (const [home, path] of [
      ["judge", "/judge?discord=linked"],
      ["scan", "/scan?discord=linked"],
    ]) {
      answer = () => json({ ok: true, then: "portal", hackathon: HACKATHON, home });
      expect(where(await call())).toBe(path);
    }
    answer = () => json({ ok: true, then: "portal", hackathon: HACKATHON, home: "volunteer" });
    expect(where(await call())).toMatch(/^\/hackathons\/[^/]+\/volunteer\?discord=linked$/);
  });

  it("goes on to the server invite when the link was started for it", async () => {
    answer = () =>
      json({ ok: true, then: "invite", inviteUrl: "https://discord.gg/abc", hackathon: HACKATHON, home: "hackathon" });

    const response = await call();

    expect(response.headers.get("location")).toBe("https://discord.gg/abc");
  });

  it("goes back to the page the card is on with why it failed, and how long to wait", async () => {
    answer = () =>
      json({ ok: false, reason: "rate_limited", retryAfter: 5, hackathon: HACKATHON, home: "judge" });

    expect(where(await call())).toBe("/judge?discord=error&reason=rate_limited&retry=5");

    answer = () => json({ ok: false, reason: "already_linked", hackathon: HACKATHON, home: "scan" });
    expect(where(await call())).toBe("/scan?discord=error&reason=already_linked");
  });

  it("goes back to the dashboard when no edition is known", async () => {
    for (const reason of ["bad_state", "cancelled", "not_accepted", "discord_error"]) {
      answer = () => json({ ok: false, reason });

      expect(where(await call())).toBe(`/dashboard?discord=error&reason=${reason}`);
    }
  });

  it("spends the state: the cookie is cleared whatever the answer", async () => {
    for (const reply of [
      () => json({ ok: true, then: "portal", hackathon: HACKATHON, home: "hackathon" }),
      () => json({ ok: false, reason: "bad_state" }),
      () => json({ code: "unavailable", message: "x" }, 503),
    ]) {
      answer = reply;

      const cookie = (await call()).headers.get("set-cookie") ?? "";

      expect(cookie).toContain("discord_link_state=;");
      expect(cookie).toMatch(/Max-Age=0|Expires=Thu, 01 Jan 1970/);
      expect(cookie).toMatch(/Path=\/api\/discord/);
    }
  });

  it("sends no state when the browser does not hold the one that came back", async () => {
    for (const cookie of [
      "__Secure-authjs.session-token=tok-1",
      "__Secure-authjs.session-token=tok-1; discord_link_state=another.state",
    ]) {
      sent = [];

      await call(`?code=c0de&state=${STATE}`, cookie);

      expect(sent[0]?.body).toEqual({ code: "c0de" });
    }
  });

  it("tells Go when Discord sent an error, or no code", async () => {
    await call(`?error=access_denied&state=${STATE}`);
    expect(sent[0]?.body).toEqual({ state: STATE, denied: true });

    sent = [];
    await call(`?state=${STATE}`);
    expect(sent[0]?.body).toEqual({ state: STATE });
  });

  it("sends someone who is signed out to sign in", async () => {
    answer = () => json({ code: "unauthenticated", message: "Not authenticated" }, 401);

    const response = await call(undefined, "");

    expect(new URL(response.headers.get("location") ?? "").pathname).toBe("/login");
    expect(sent[0]?.headers.get("x-query-session")).toBeNull();
  });

  it("is not found when Go says Discord is not set up", async () => {
    answer = () => json({ code: "not_found", message: "Not available" }, 404);

    const response = await call();

    expect(response.status).toBe(404);
    expect(await response.json()).toEqual({ error: "Not available" });
  });

  it("goes back to the dashboard with a Discord error when Go fails", async () => {
    answer = () => json({ code: "internal", message: "An unexpected error occurred" }, 500);

    expect(where(await call())).toBe("/dashboard?discord=error&reason=discord_error");
  });
});
