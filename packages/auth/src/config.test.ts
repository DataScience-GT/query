import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type * as Throttle from "@query/db/services/auth-throttle";

const state = vi.hoisted(() => ({
  // Committed slot counts; a transaction works on a copy and commits on success.
  committed: {} as Record<string, number>,
  caps: {} as Record<string, number>,
  inserts: 0,
  dbCalls: 0,
  cleared: [] as string[],
  // What the next send throws, when a test wants the provider to refuse.
  sendError: null as unknown,
  mail: [] as { subject: string; text: string; html: string }[],
}));

vi.mock("@query/core", () => ({ NOREPLY_EMAIL: "n@x.test", ORG_NAME_SPOKEN: "Org" }));
vi.mock("@query/core/server", () => ({ siteOrigin: () => "https://query.example" }));
vi.mock("@query/db/services/membership", () => ({
  linkPaidPaymentByVerifiedEmail: async () => undefined,
}));
vi.mock("@query/db/services/auth-throttle", async (importOriginal) => ({
  // The caps and how a request maps onto them are the real ones.
  ...(await importOriginal<typeof Throttle>()),
  CODES_PER_IDENTIFIER_PER_HOUR: 5,
  GLOBAL_CODES_PER_HOUR: 300,
  GLOBAL_THROTTLE_KEY: "*global*",
  isLockedOut: async () => false,
  clearFailures: async (_tx: unknown, identifier: string) => {
    state.cleared.push(identifier);
  },
  takeCodeSlot: async (
    tx: { slots: Record<string, number> },
    key: string,
    max: number,
  ) => {
    const used = tx.slots[key] ?? 0;
    if (used >= max) return false;
    tx.slots[key] = used + 1;
    return true;
  },
}));
vi.mock("@query/db", () => ({
  db: {
    transaction: async (fn: (tx: unknown) => Promise<boolean>) => {
      state.dbCalls += 1;
      const slots = { ...state.committed };
      const tx = {
        slots,
        execute: async (query: unknown) => {
          const text = JSON.stringify(query);
          if (text.includes("INSERT INTO")) state.inserts += 1;
          return { rows: [] };
        },
      };
      const result = await fn(tx);
      state.committed = slots;
      return result;
    },
    execute: async () => {
      state.dbCalls += 1;
      return { rows: [] };
    },
  },
}));
vi.mock("nodemailer", () => ({
  createTransport: () => ({
    sendMail: async (message: { subject: string; text: string; html: string }) => {
      if (state.sendError) throw state.sendError;
      state.mail.push(message);
      return { rejected: [], pending: [] };
    },
  }),
}));

import { authConfig } from "./config";
import { runCodeRequest } from "./sign-in-attempt";

const authorize = authConfig.callbacks?.signIn as (params: {
  user: unknown;
  account: unknown;
  profile: unknown;
}) => Promise<unknown>;
const onSignIn = authConfig.events?.signIn as (
  message: unknown,
) => Promise<void>;

const signInCallback = (account: unknown, profile: unknown) =>
  authorize({ user: { id: "u1", email: "m@x.test" }, account, profile });

type Provider = {
  id: string;
  sendVerificationRequest?: (p: unknown) => Promise<void>;
  options?: { sendVerificationRequest?: (p: unknown) => Promise<void> };
};

const send = (identifier: string) => {
  const provider = (authConfig.providers as Provider[]).find(
    (p) => p.id === "nodemailer",
  );
  const fn =
    provider?.options?.sendVerificationRequest ??
    provider?.sendVerificationRequest;
  if (!fn) throw new Error("nodemailer provider not found");
  return fn({ identifier, provider: { server: {}, from: "n@x.test" } });
};

describe("email code send throttle", () => {
  beforeEach(() => {
    state.committed = {};
    state.inserts = 0;
  });

  it("does not spend global slots once an address is past its own cap", async () => {
    for (let i = 0; i < 5; i += 1) await send("a@x.test");
    expect(state.committed["*global*"]).toBe(5);

    // Five codes sent; every further post for this address is refused.
    for (let i = 0; i < 20; i += 1) await send("a@x.test");
    expect(state.committed["*global*"]).toBe(5);
    expect(state.committed["a@x.test"]).toBe(5);
    expect(state.inserts).toBe(5);
  });

  it("rolls back the address slot when the global cap refuses", async () => {
    state.committed = { "*global*": 300 };
    await send("b@x.test");
    expect(state.committed["b@x.test"]).toBeUndefined();
  });
});

describe("the sign-in code email", () => {
  beforeEach(() => {
    state.committed = {};
    state.mail.length = 0;
  });

  it("puts the code, and the same words as before, in the shared calm shell", async () => {
    await send("code@x.test");

    const [message] = state.mail;
    const code = /sign-in code is: (\d{6})/.exec(message?.text ?? "")?.[1];
    expect(code).toBeDefined();
    expect(message?.html).toContain(`>${code}</p>`);
    expect(message?.html).toContain("Your Verification Code");
    expect(message?.html).toContain("Enter this code on <strong>query.example</strong> to sign in.");
    expect(message?.html).toContain("It expires in 10 minutes.");
    expect(message?.html).toContain("If you didn&#039;t request this email, you can safely ignore it.");
    expect(message?.html).not.toContain("gradient");
    expect(message?.html).not.toContain("text-align: center");
  });
});

describe("email code send when the mail account refuses", () => {
  beforeEach(() => {
    state.committed = {};
  });
  afterEach(() => {
    state.sendError = null;
  });

  // Auth.js reduces anything thrown here to `error=Configuration`, so a quota
  // error has to leave through the request, not through a throw.
  it("answers the request as limited, instead of failing it, when the account is out of quota", async () => {
    state.sendError = Object.assign(new Error("Mail command failed"), {
      code: "EENVELOPE",
      command: "MAIL FROM",
      responseCode: 550,
      response: "550-5.4.5 Daily user sending quota exceeded.",
    });

    const result = await runCodeRequest("203.0.113.9", () =>
      send("quota@x.test"),
    );

    expect(result).toMatchObject({ limited: true, busy: false, linkOnly: false });
  });

  it("still fails the request for a refusal the address caused", async () => {
    state.sendError = Object.assign(new Error("Recipient command failed"), {
      code: "EENVELOPE",
      command: "RCPT TO",
      responseCode: 550,
      response: "550 5.1.1 The email account does not exist",
    });

    await expect(
      runCodeRequest("203.0.113.9", () => send("nobody@x.test")),
    ).rejects.toThrow("Failed to send verification email");
  });

  it("does not say limited when the send went out", async () => {
    const result = await runCodeRequest("203.0.113.9", () =>
      send("fine@x.test"),
    );

    expect(result).toMatchObject({ limited: false, busy: false });
  });
});

describe("a successful sign-in", () => {
  beforeEach(() => {
    state.cleared = [];
  });

  it("lifts the address's lock on code guesses, whichever way it signed in", async () => {
    for (const provider of ["google", "discord"]) {
      await onSignIn({
        user: { id: "u1", email: " Mixed.Case@X.test ", name: "M" },
        account: { provider },
      });
    }

    expect(state.cleared).toEqual(["mixed.case@x.test", "mixed.case@x.test"]);
  });

  it("clears nothing for a sign-in that carries no address", async () => {
    await onSignIn({ user: { id: "u1", email: undefined }, account: {} });

    expect(state.cleared).toEqual([]);
  });
});

describe("Discord sign-in", () => {
  const discord = { provider: "discord", access_token: "t" };

  beforeEach(() => {
    state.dbCalls = 0;
  });

  it("accepts a profile whose email Discord has verified", async () => {
    await expect(
      signInCallback(discord, { verified: true, email: "m@x.test" }),
    ).resolves.toBe(true);
  });

  it("refuses an unverified email", async () => {
    await expect(
      signInCallback(discord, { verified: false, email: "victim@gatech.edu" }),
    ).resolves.toBe(false);
  });

  it("refuses a profile with no verified flag or no email", async () => {
    await expect(
      signInCallback(discord, { email: "victim@gatech.edu" }),
    ).resolves.toBe(false);
    await expect(
      signInCallback(discord, { verified: true, email: null }),
    ).resolves.toBe(false);
    await expect(signInCallback(discord, undefined)).resolves.toBe(false);
  });

  it("leaves other providers alone", async () => {
    await expect(
      signInCallback({ provider: "google" }, { email_verified: true }),
    ).resolves.toBe(true);
  });

  // Roles come only from /api/discord/connect after acceptance. A login holds an
  // `identify email` token, so the sign-in path may not call Discord or touch
  // the database itself; Auth.js's adapter does the account row afterwards.
  it("calls no Discord API and writes nothing of its own", async () => {
    const fetchSpy = vi.fn();
    vi.stubGlobal("fetch", fetchSpy);
    try {
      await signInCallback(discord, { verified: true, email: "m@x.test" });
      await onSignIn({
        user: { id: "u1", email: "m@x.test", name: "M" },
        account: discord,
        isNewUser: true,
      });
    } finally {
      vi.unstubAllGlobals();
    }
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(state.dbCalls).toBe(0);
  });
});
