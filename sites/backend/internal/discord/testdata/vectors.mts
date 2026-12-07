// Reference for golden.json. The TypeScript is the source of truth for the two
// formats Go has to read and write:
//
//   node testdata/vectors.mts gen     writes the "ts" section: what the TypeScript made
//   node testdata/vectors.mts verify  opens and verifies the "go" section with the TypeScript
//
// The "go" section is written by `go test ./internal/discord -run Golden -update`.
// Delete this file with packages/api.
import { readFileSync, writeFileSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { sealToken, openToken } from "../../../../../packages/api/src/services/discord/token-crypto.ts";
import { signState, verifyState } from "../../../../../packages/api/src/services/discord/state.ts";

const file = fileURLToPath(new URL("./golden.json", import.meta.url));
const read = () => {
  try {
    return JSON.parse(readFileSync(file, "utf8"));
  } catch {
    return {};
  }
};

const SECRET = "golden-secret-0123456789-0123456789-0123456789";
const NOW = 1_800_000_000_000;

if (process.argv[2] === "gen") {
  const tokens = [
    { userId: "user-1", plain: "a-discord-access-token" },
    { userId: "user_01H8Z", plain: "refresh.token/with+symbols=" },
    { userId: "ünïcode-user", plain: "tok-\u{1F338}-bloom" },
  ].map((t) => ({ secret: SECRET, ...t, sealed: sealToken(t.plain, SECRET, t.userId) }));

  const inputs = [
    { u: "user-1", h: "8c0e5f7a-0000-4000-8000-000000000001", r: 1 as const, t: "invite" as const },
    { u: "user-1", h: "8c0e5f7a-0000-4000-8000-000000000001", r: 0 as const, t: "portal" as const },
    { u: "ünïcode-user", h: "8c0e5f7a-0000-4000-8000-000000000002", r: null, t: "portal" as const },
  ];
  const states = inputs.map((input) => ({
    secret: SECRET,
    now: NOW,
    input,
    token: signState(input, SECRET, NOW),
  }));

  const authorize = new URL("https://discord.com/oauth2/authorize");
  authorize.searchParams.set("response_type", "code");
  authorize.searchParams.set("client_id", "1234567890");
  authorize.searchParams.set("scope", "identify role_connections.write");
  authorize.searchParams.set("prompt", "consent");
  authorize.searchParams.set("redirect_uri", "https://datasciencegt.org/api/discord/callback");
  authorize.searchParams.set("state", states[0]!.token);

  writeFileSync(
    file,
    JSON.stringify({ ...read(), ts: { tokens, states, authorizeUrl: authorize.toString() } }, null, 2) + "\n",
  );
} else if (process.argv[2] === "verify") {
  const go = read().go;
  let bad = 0;
  const check = (name: string, ok: boolean) => {
    console.log(`${ok ? "ok  " : "FAIL"} ${name}`);
    if (!ok) bad++;
  };
  for (const t of go.tokens) {
    check(`opens a token Go sealed for ${t.userId}`, openToken(t.sealed, t.secret, t.userId) === t.plain);
    check(`refuses it for another person`, openToken(t.sealed, t.secret, "someone-else") === null);
  }
  for (const s of go.states) {
    const got = verifyState(s.token, s.secret, { now: s.now, userId: s.input.u });
    check(
      `verifies a state Go signed for ${s.input.u} (r=${s.input.r})`,
      !!got && got.u === s.input.u && got.h === s.input.h && got.r === s.input.r && got.t === s.input.t,
    );
    check(`rejects it for another person`, verifyState(s.token, s.secret, { now: s.now, userId: "x" }) === null);
    check(`rejects it once expired`, verifyState(s.token, s.secret, { now: s.now + 10 * 60_000 + 1 }) === null);
  }
  process.exit(bad ? 1 : 0);
} else {
  throw new Error("usage: vectors.mts gen|verify");
}
