import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

import { POST } from "../route";

const GO = "http://localhost:18017";

type Sent = { url: string; init: RequestInit & { headers: Headers } };
let sent: Sent[];
let answer: () => Response;

beforeEach(() => {
  sent = [];
  answer = () => Response.json({ received: true });
  vi.stubEnv("BACKEND_URL", GO);
  vi.stubEnv("NEXTAUTH_URL", "https://query.example");
  vi.spyOn(globalThis, "fetch").mockImplementation((async (
    url: string,
    init: Sent["init"],
  ) => {
    sent.push({
      url: String(url),
      init: { ...init, headers: new Headers(init.headers) },
    });
    return answer();
  }) as unknown as typeof fetch);
});
afterEach(() => {
  vi.restoreAllMocks();
  vi.unstubAllEnvs();
});

/** The one call Go got. */
function call(): Sent {
  const [only, ...rest] = sent;
  if (!only || rest.length > 0) throw new Error(`${sent.length} calls`);
  return only;
}

// The bytes Stripe signed, which a re-encoded copy would not match.
const body = '{"id":"evt_1",\n "note":"café ☃"}';

const delivery = (headers: Record<string, string> = {}) =>
  new Request("https://query.example/api/webhooks/stripe", {
    method: "POST",
    body,
    headers: {
      "content-type": "application/json",
      "stripe-signature": "t=1,v1=abc",
      ...headers,
    },
  });

describe("the Stripe webhook route", () => {
  it("sends the signed body and its signature to Go as they came", async () => {
    const res = await POST(delivery());

    expect(res.status).toBe(200);
    expect(await res.json()).toEqual({ received: true });
    expect(call().url).toBe(`${GO}/webhooks/stripe`);
    expect(call().init.method).toBe("POST");
    expect(call().init.headers.get("stripe-signature")).toBe("t=1,v1=abc");
    expect(await new Response(call().init.body as BodyInit).text()).toBe(body);
  });

  it("gives Stripe the status and body Go answered", async () => {
    answer = () =>
      Response.json({ error: "Invalid signature" }, { status: 400 });

    const res = await POST(delivery());

    expect(res.status).toBe(400);
    expect(await res.json()).toEqual({ error: "Invalid signature" });
  });

  it("does not hand Go an identity header the sender made up", async () => {
    await POST(delivery({ "x-query-session": "stolen" }));

    expect(call().init.headers.get("x-query-session")).toBeNull();
  });

  it("does not claim success when Go cannot be reached", async () => {
    vi.spyOn(console, "error").mockImplementation(() => undefined);
    vi.mocked(fetch).mockRejectedValue(new TypeError("fetch failed"));

    const res = await POST(delivery());

    // Stripe retries anything that is not 2xx.
    expect(res.status).toBe(503);
  });
});
