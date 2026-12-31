import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { AuthIssueOutcome } from "@query/contract/gen/query/v1/authjs_pb";

const state = vi.hoisted(() => ({
  // What the next IssueCode answers, as Go would.
  outcome: 1 as number,
  issued: [] as { identifier: string; code: string; clientIp?: string }[],
  discarded: [] as { identifier: string; code: string }[],
  cleared: [] as string[],
  limitsRecorded: [] as boolean[],
  readHangs: false,
  recordError: null as unknown,
  clearError: null as unknown,
  // What the next send throws, when a test wants the provider to refuse.
  sendError: null as unknown,
  mail: [] as { subject: string; text: string; html: string }[],
}));

vi.stubEnv("BACKEND_URL", "http://localhost:8080");
vi.mock("@query/core", () => ({ NOREPLY_EMAIL: "n@x.test", ORG_NAME_SPOKEN: "Org" }));
vi.mock("@query/core/server", () => ({ siteOrigin: () => "https://query.example" }));
vi.mock("../backend", () => ({
  authService: () => ({
    issueCode: async (request: {
      identifier: string;
      code: string;
      clientIp?: string;
    }) => {
      state.issued.push(request);
      return { outcome: state.outcome };
    },
    markEmailLimited: async ({ daily }: { daily: boolean }) => {
      if (state.recordError) throw state.recordError;
      state.limitsRecorded.push(daily);
    },
    getEmailLimit: async () => {
      if (state.readHangs) await new Promise(() => undefined);
      if (state.recordError) throw state.recordError;
      return { limited: state.limitsRecorded.length > 0 };
    },
    discardCode: async (request: { identifier: string; code: string }) => {
      state.discarded.push(request);
    },
    clearFailures: async ({ email }: { email: string }) => {
      if (state.clearError) throw state.clearError;
      state.cleared.push(email);
    },
  }),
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

import { authConfig } from "../config";
import { emailSignInLimited } from "../email-limit";
import { runCodeRequest } from "../sign-in-attempt";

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

describe("email code send, as Go answers it", () => {
  beforeEach(() => {
    state.outcome = AuthIssueOutcome.CODE;
    state.issued = [];
    state.discarded = [];
    state.mail.length = 0;
  });

  it("asks Go for a slot with the code it will mail and the client's address", async () => {
    const result = await runCodeRequest("203.0.113.9", () => send("a@x.test"));

    const [issued] = state.issued;
    expect(issued).toMatchObject({
      identifier: "a@x.test",
      clientIp: "203.0.113.9",
    });
    expect(issued?.code).toMatch(/^\d{6}$/);
    expect(state.mail[0]?.text).toContain(`code is: ${issued?.code}`);
    expect(result).toMatchObject({ busy: false, linkOnly: false });
  });

  it("sends nothing and says codes are busy when a cap refuses", async () => {
    state.outcome = AuthIssueOutcome.BUSY;

    const result = await runCodeRequest("203.0.113.9", () => send("b@x.test"));

    expect(state.mail).toHaveLength(0);
    expect(result).toMatchObject({ busy: true, linkOnly: false });
  });

  it("sends nothing, and nothing is wrong, for a repeat inside the minute", async () => {
    state.outcome = AuthIssueOutcome.RECENT;

    const result = await runCodeRequest("203.0.113.9", () => send("c@x.test"));

    expect(state.mail).toHaveLength(0);
    expect(result).toMatchObject({ busy: false, linkOnly: false });
  });

  it("emails a link, and no code, to an address locked out of codes", async () => {
    state.outcome = AuthIssueOutcome.LINK;

    const result = await runCodeRequest("203.0.113.9", () => send("d@x.test"));

    const [message] = state.mail;
    expect(message?.text).toMatch(/Use this link to sign in/);
    expect(message?.text).not.toMatch(/\b\d{6}\b/);
    expect(message?.subject).not.toMatch(/\b\d{6}\b/);
    expect(result).toMatchObject({ linkOnly: true });
  });

  it("takes the code back when it could not be sent, but not a link", async () => {
    state.sendError = new Error("down");
    await expect(
      runCodeRequest("203.0.113.9", () => send("e@x.test")),
    ).rejects.toThrow("Failed to send verification email");
    expect(state.discarded).toEqual([
      { identifier: "e@x.test", code: state.issued[0]?.code },
    ]);

    state.discarded = [];
    state.outcome = AuthIssueOutcome.LINK;
    await expect(
      runCodeRequest("203.0.113.9", () => send("e@x.test")),
    ).rejects.toThrow("Failed to send verification email");
    expect(state.discarded).toEqual([]);
    state.sendError = null;
  });
});

describe("the sign-in code email", () => {
  beforeEach(() => {
    state.outcome = AuthIssueOutcome.CODE;
    state.mail.length = 0;
  });

  it("sends the code as one run of digits, in the text and the HTML", async () => {
    await send("code@x.test");

    const [message] = state.mail;
    const code = /sign-in code is: (\d{6})/.exec(message?.text ?? "")?.[1];
    expect(code).toBeDefined();
    expect(message?.html).toContain(`>${code}</td>`);
  });
});

describe("email code send when the mail account refuses", () => {
  beforeEach(() => {
    state.outcome = AuthIssueOutcome.CODE;
    state.limitsRecorded = [];
  });
  afterEach(() => {
    state.sendError = null;
    state.recordError = null;
    state.readHangs = false;
    vi.useRealTimers();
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
    expect(state.limitsRecorded).toEqual([true]);
    await expect(emailSignInLimited()).resolves.toBe(true);
  });

  it("records a passing refusal as one, not as the daily quota", async () => {
    state.sendError = Object.assign(new Error("Invalid login"), {
      code: "EAUTH",
      responseCode: 454,
      response: "454 4.7.0 Too many login attempts, please try again later.",
    });

    await runCodeRequest("203.0.113.9", () => send("quota@x.test"));

    expect(state.limitsRecorded).toEqual([false]);
  });

  it("gives up on a read that never settles, so the code is offered", async () => {
    vi.useFakeTimers();
    state.readHangs = true;

    const read = emailSignInLimited();
    await vi.advanceTimersByTimeAsync(1_500);

    await expect(read).resolves.toBe(false);
    expect(vi.getTimerCount()).toBe(0);
  });

  it("still answers as limited when that cannot be recorded or read", async () => {
    state.sendError = new Error("550 5.4.5 Daily user sending quota exceeded");
    state.recordError = new Error("down");

    const result = await runCodeRequest("203.0.113.9", () =>
      send("quota@x.test"),
    );

    expect(result).toMatchObject({ limited: true });
    await expect(emailSignInLimited()).resolves.toBe(false);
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
    expect(state.limitsRecorded).toEqual([]);
  });

  it.each(["<@x daily sending quota>", "<@x 5.4.5 y>", "a@x\u0000y.test"])(
    "refuses %j before it can reach the mail account",
    async (address) => {
      state.issued = [];
      state.sendError = new Error(`553-5.1.3 The address ${address} is not valid`);

      await expect(
        runCodeRequest("203.0.113.9", () => send(address)),
      ).rejects.toThrow("Invalid email address.");
      expect(state.issued).toEqual([]);
      expect(state.limitsRecorded).toEqual([]);
    },
  );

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
    state.clearError = null;
  });

  it("lifts the address's lock on code guesses, whichever way it signed in", async () => {
    for (const provider of ["google", "discord"]) {
      await onSignIn({
        user: { id: "u1", email: " Mixed.Case@X.test ", name: "M" },
        account: { provider },
      });
    }

    // Go folds the spelling, the way the code route keys its rows.
    expect(state.cleared).toEqual([" Mixed.Case@X.test ", " Mixed.Case@X.test "]);
  });

  it("never lets a failure break the sign-in", async () => {
    state.clearError = new Error("down");
    await expect(
      onSignIn({ user: { id: "u1", email: "m@x.test" }, account: {} }),
    ).resolves.toBeUndefined();
  });

  it("does nothing for a sign-in that carries no address", async () => {
    await onSignIn({ user: { id: "u1", email: undefined }, account: {} });

    expect(state.cleared).toEqual([]);
  });
});

describe("Discord sign-in", () => {
  const discord = { provider: "discord", access_token: "t" };

  beforeEach(() => {
    state.cleared = [];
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

  it("refuses a Google profile unless it says email_verified is true", async () => {
    const google = { provider: "google" };
    await expect(signInCallback(google, { email_verified: false })).resolves.toBe(false);
    await expect(signInCallback(google, { email: "victim@gatech.edu" })).resolves.toBe(false);
    await expect(signInCallback(google, undefined)).resolves.toBe(false);
  });

  // Nothing calls Google after sign-in, so a long-lived token would only be stored.
  it("asks Google for no offline access and keeps the CSRF checks", () => {
    const google = (authConfig.providers as { id?: string; options?: { checks?: string[]; authorization?: { params?: object } } }[]).find(
      ({ id }) => id === "google",
    );
    expect(google?.options?.authorization?.params).toEqual({
      prompt: "select_account",
      response_type: "code",
    });
    expect(google?.options?.checks).toEqual(["pkce", "state"]);
  });

  it("keeps a sign-in redirect on this site", async () => {
    const redirect = authConfig.callbacks?.redirect as (params: {
      url: string;
      baseUrl: string;
    }) => Promise<string>;
    await expect(
      redirect({ url: "/dashboard", baseUrl: "https://query.example" }),
    ).resolves.toBe("https://query.example/dashboard");
    await expect(
      redirect({ url: "//evil.example", baseUrl: "https://query.example" }),
    ).resolves.toBe("https://query.example");
  });

  it("leaves other providers alone", async () => {
    await expect(
      signInCallback({ provider: "google" }, { email_verified: true }),
    ).resolves.toBe(true);
  });

  // Roles come only from /api/discord/connect after acceptance. A login holds an
  // `identify email` token, so the sign-in path may not call Discord or touch
  // the backend itself; Auth.js's adapter does the account row afterwards.
  it("calls no Discord API and, in the sign-in callback, writes nothing", async () => {
    const fetchSpy = vi.fn();
    vi.stubGlobal("fetch", fetchSpy);
    try {
      await signInCallback(discord, { verified: true, email: "m@x.test" });
    } finally {
      vi.unstubAllGlobals();
    }
    expect(fetchSpy).not.toHaveBeenCalled();
    expect(state.cleared).toEqual([]);
  });
});
