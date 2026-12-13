import { NextRequest } from "next/server";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { GET } from "../route";

const GO = "http://localhost:18010";
const STATE = "eyJ1IjoidSJ9.sig";
const AUTHORIZE = `https://discord.com/oauth2/authorize?response_type=code&client_id=1&state=${STATE}`;

type Sent = { url: string; body: Record<string, unknown>; headers: Headers };
let sent: Sent[];
let answer: () => Response;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), {
    status,
    headers: { "content-type": "application/json" },
  });
const refusal = (code: string, message: string, status: number) =>
  json({ code, message }, status);

beforeEach(() => {
  sent = [];
  answer = () => json({ url: AUTHORIZE, state: STATE });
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

const call = (query = "", cookie = "__Secure-authjs.session-token=tok-1") =>
  GET(
    new NextRequest(`https://query.example/api/discord/connect${query}`, {
      headers: { cookie, "x-forwarded-for": "203.0.113.9" },
    }),
  );

const to = (response: Response) => new URL(response.headers.get("location") ?? "");

describe("GET /api/discord/connect", () => {
  it("sends the browser to Discord with the state Go signed, and keeps the state in a cookie", async () => {
    const response = await call();

    expect(response.status).toBe(307);
    expect(response.headers.get("location")).toBe(AUTHORIZE);
    const cookie = response.headers.get("set-cookie") ?? "";
    expect(cookie).toContain(`discord_link_state=${STATE}`);
    expect(cookie).toMatch(/HttpOnly/i);
    expect(cookie).toMatch(/SameSite=lax/i);
    expect(cookie).toMatch(/Path=\/api\/discord/);
    expect(cookie).toMatch(/Max-Age=600/);
    expect(cookie).toMatch(/Secure/i);
  });

  it("asks Go as the person who made the request, and never calls Discord itself", async () => {
    await call("?hackathon=8c0e5f7a-0000-4000-8000-000000000001&ramadan=1&then=invite");

    expect(sent).toHaveLength(1);
    expect(sent[0]?.url).toBe(`${GO}/rpc/query.v1.DiscordService/StartLink`);
    expect(sent[0]?.headers.get("x-query-session")).toBe("tok-1");
    expect(sent[0]?.headers.get("x-query-client-ip")).toBe("203.0.113.9");
    expect(sent[0]?.body).toEqual({
      hackathonId: "8c0e5f7a-0000-4000-8000-000000000001",
      ramadan: true,
      then: "invite",
    });
  });

  it("reads the Ramadan choice as yes, no, or none, and anything but invite as the portal", async () => {
    const asked = async (query: string) => {
      sent = [];
      await call(query);
      return sent[0]?.body;
    };

    expect(await asked("?ramadan=0")).toEqual({ ramadan: false, then: "portal" });
    expect(await asked("?ramadan=yes")).toEqual({ then: "portal" });
    expect(await asked("?then=elsewhere")).toEqual({ then: "portal" });
    expect(await asked("")).toEqual({ then: "portal" });
  });

  it("drops a hackathon that is not a uuid, as the link without one", async () => {
    await call("?hackathon=not-a-uuid");

    expect(sent[0]?.body).toEqual({ then: "portal" });
  });

  it("sends someone who is signed out to sign in and back", async () => {
    answer = () => refusal("unauthenticated", "Not authenticated", 401);

    const response = await call("?then=invite", "");

    const url = to(response);
    expect(url.pathname).toBe("/login");
    expect(url.searchParams.get("callbackUrl")).toBe("/api/discord/connect?then=invite");
    expect(sent[0]?.headers.get("x-query-session")).toBeNull();
  });

  it("is not found when Go says Discord is not set up", async () => {
    answer = () => refusal("not_found", "Not available", 404);

    const response = await call();

    expect(response.status).toBe(404);
    expect(await response.json()).toEqual({ error: "Not available" });
  });

  it("goes back to the dashboard with why, when there is nothing to link or the limit is spent", async () => {
    for (const reason of ["not_accepted", "rate_limited"]) {
      answer = () => json({ reason });

      const response = await call();

      const url = to(response);
      expect(`${url.pathname}${url.search}`).toBe(`/dashboard?discord=error&reason=${reason}`);
      expect(response.headers.get("set-cookie")).toBeNull();
    }
  });

  it("goes back to the dashboard with a Discord error when Go cannot be reached", async () => {
    vi.stubEnv("BACKEND_URL", "");

    const response = await call();

    const url = to(response);
    expect(`${url.pathname}${url.search}`).toBe("/dashboard?discord=error&reason=discord_error");
    expect(sent).toEqual([]);
  });
});
