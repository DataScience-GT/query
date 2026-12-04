import { existsSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { availableParallelism, tmpdir } from "node:os";
import { join } from "node:path";
import { fileURLToPath } from "node:url";
import type * as ChildProcess from "node:child_process";
import { afterAll, afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import {
  cpsatAssignmentProblem,
  cpsatProblem,
  readCpsatAssignments,
  readCpsatSolution,
} from "./cpsat-bridge";
import { CPSAT_UNAVAILABLE, cpsatAvailable, runCpsat } from "./cpsat-runner";
import type { PlanInputs } from "./inputs";

// Node stands in for Python: each test writes a small script that behaves
// like one way cpsat.py can end. Node has no -I, so the spawn below drops it
// for Node only, and records what the runner asked for.
const spawned = vi.hoisted(
  () => [] as { command: string; args: string[]; child: ChildProcess.ChildProcess }[],
);
vi.mock("node:child_process", async (importOriginal) => {
  const real = await importOriginal<typeof ChildProcess>();
  return {
    ...real,
    spawn: (command: string, args: string[], options: ChildProcess.SpawnOptions) => {
      const forNode = command === process.execPath ? args.filter((a) => a !== "-I") : args;
      const child = real.spawn(command, forNode, options);
      spawned.push({ command, args, child });
      return child;
    },
  };
});

const inputs: PlanInputs = {
  rooms: [
    { id: "g1", challengeId: "general", buildingId: "ENG" },
    { id: "g2", challengeId: "general", buildingId: "HEC" },
    { id: "s1", challengeId: "sp1", buildingId: "HEC" },
  ],
  tasks: [
    { entryId: "a", challengeId: "general", sponsor: false },
    { entryId: "a", challengeId: "sp1", sponsor: true },
    { entryId: "b", challengeId: "general", sponsor: false },
    { entryId: "b", challengeId: "sp1", sponsor: true },
    { entryId: "c", challengeId: "general", sponsor: false },
  ],
  slots: 4,
  sameGap: 1,
  crossGap: 2,
};

// The optimum (see cpsat-bridge.test.ts), sent as the hint so the fake
// script can hand it back.
const problem = cpsatProblem(inputs, "fp-test", [
  { entryId: "a", challengeId: "general", roomId: "g2", slot: 2 },
  { entryId: "a", challengeId: "sp1", roomId: "s1", slot: 0 },
  { entryId: "b", challengeId: "general", roomId: "g2", slot: 3 },
  { entryId: "b", challengeId: "sp1", roomId: "s1", slot: 1 },
  { entryId: "c", challengeId: "general", roomId: "g2", slot: 0 },
]);

/** Reads the problem file it is given, then runs `body` with it as `problem`. */
const reading = (body: string) => `
{
  const problem = JSON.parse(require("node:fs").readFileSync(process.argv[2], "utf8"));
  const answer = (status, placements) =>
    process.stdout.write(JSON.stringify({
      format: "query-judging-schedule-solution",
      version: 1,
      fingerprint: problem.fingerprint,
      status,
      relaxed: false,
      placements,
      reasons: status === "infeasible" ? ["challenge sp1: 3 presentations but only 2 room slots"] : [],
    }));
  ${body}
}
`;

const dir = mkdtempSync(join(tmpdir(), "cpsat-runner-"));
let scripts = 0;

/** Points JUDGING_CPSAT_SCRIPT at a new fake cpsat.py. */
function fakeScript(source: string) {
  const path = join(dir, `fake-${++scripts}.js`);
  writeFileSync(path, source);
  vi.stubEnv("JUDGING_CPSAT_SCRIPT", path);
}

beforeEach(() => {
  spawned.length = 0;
  vi.stubEnv("JUDGING_CPSAT_PYTHON", process.execPath);
  vi.stubEnv("JUDGING_CPSAT_URL", "");
});

afterEach(() => {
  vi.unstubAllEnvs();
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
  vi.useRealTimers();
});

afterAll(() => rmSync(dir, { recursive: true, force: true }));

describe("cpsatAvailable", () => {
  it("needs JUDGING_CPSAT_PYTHON", async () => {
    fakeScript("");
    vi.stubEnv("JUDGING_CPSAT_PYTHON", "");
    expect(cpsatAvailable()).toBe(false);
    expect(await runCpsat(problem)).toEqual({
      status: "failed",
      reason: CPSAT_UNAVAILABLE,
      log: [],
    });
    expect(spawned).toHaveLength(0);
  });

  it("needs the script", () => {
    vi.stubEnv("JUDGING_CPSAT_SCRIPT", join(dir, "missing.py"));
    expect(cpsatAvailable()).toBe(false);
  });

  it("finds cpsat.py in the repo when JUDGING_CPSAT_SCRIPT is unset", () => {
    vi.stubEnv("JUDGING_CPSAT_SCRIPT", "");
    expect(cpsatAvailable()).toBe(true);
  });
});

// Every case here starts a real process, which alone can take seconds on a
// busy machine; the default 5s made them flaky rather than wrong.
describe("runCpsat", { timeout: 30_000 }, () => {
  it("passes the problem as a file and returns what the script printed", async () => {
    fakeScript(reading(`console.error("strict: full cross-building breaks"); answer("optimal", problem.hint);`));
    const run = await runCpsat(problem);
    expect(run).toMatchObject({
      status: "solved",
      log: ["strict: full cross-building breaks"],
    });
    if (run.status !== "solved") throw new Error("should have solved");

    // The output is read like an upload: fingerprint and rules both checked.
    expect(readCpsatSolution(inputs, "fp-test", run.solution)).toMatchObject({
      ok: true,
      score: [2, 0, 4, 0, -2],
    });
    // cpsat.py takes a path, the same as on an organiser's laptop. The file
    // is gone once the run is over.
    const file = spawned[0]!.args[2]!;
    expect(file).toMatch(/problem\.json$/);
    expect(existsSync(file)).toBe(false);
    expect(spawned[0]!.command).toBe(process.execPath);
    expect(spawned[0]!.args).toEqual([
      "-I",
      join(dir, `fake-${scripts}.js`),
      file,
      "--time-limit",
      "20",
      "--workers",
      String(Math.min(4, availableParallelism())),
    ]);
  });

  it("keeps the time limit between 5 and 60 seconds", async () => {
    fakeScript(reading(`answer("optimal", problem.hint);`));
    await runCpsat(problem, { seconds: 1 });
    await runCpsat(problem, { seconds: 600 });
    expect(spawned.map((s) => s.args[4])).toEqual(["5", "60"]);
  });

  it("passes on a proof of infeasibility and a timeout, with the file", async () => {
    fakeScript(reading(`answer("infeasible", []); process.exitCode = 2;`));
    const infeasible = await runCpsat(problem);
    expect(infeasible.status).toBe("infeasible");
    if (infeasible.status !== "infeasible") return;
    const read = readCpsatSolution(inputs, "fp-test", infeasible.solution);
    expect(read).toMatchObject({ ok: false });
    if (!read.ok) expect(read.reason).toContain("3 presentations but only 2 room slots");

    fakeScript(reading(`answer("unknown", []); process.exitCode = 3;`));
    expect(await runCpsat(problem)).toMatchObject({ status: "timedOut" });
  });

  it("fails with the end of the log when the script does", async () => {
    fakeScript(`
for (let i = 1; i <= 30; i++) console.error("line " + i);
process.exitCode = 1;
`);
    const run = await runCpsat(problem);
    expect(run.status).toBe("failed");
    if (run.status !== "failed") return;
    expect(run.log).toHaveLength(20);
    expect(run.log[0]).toBe("line 11");
    expect(run.reason).toContain("exit code 1");
    expect(run.reason).toContain("line 30");
  });

  it("fails when Python cannot start", async () => {
    fakeScript("");
    vi.stubEnv("JUDGING_CPSAT_PYTHON", join(dir, "no-such-python"));
    const run = await runCpsat(problem);
    expect(run.status).toBe("failed");
    if (run.status === "failed") expect(run.reason).toContain("could not start");
  });

  it("kills a run that outlives its time limit", async () => {
    fakeScript(`setInterval(() => undefined, 1000);`);
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const running = runCpsat(problem, { seconds: 5 });
    // The clock starts with the script, once the problem file is written.
    while (spawned.length === 0) await new Promise((next) => setImmediate(next));
    // 5 seconds for each of two attempts, plus 60 to start and build.
    await vi.advanceTimersByTimeAsync(69_000);
    expect(spawned[0]!.child.killed).toBe(false);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(spawned[0]!.child.killed).toBe(true);

    const run = await running;
    expect(run.status).toBe("failed");
    if (run.status === "failed") expect(run.reason).toContain("after 70 seconds");
  });

  it("allows one more time limit when the script also assigns judges", async () => {
    fakeScript(`setInterval(() => undefined, 1000);`);
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const judged = cpsatProblem(inputs, "fp-test", undefined, [
      { id: "m1", kind: "member", challengeIds: ["general", "sp1"], roomId: null },
    ]);
    const running = runCpsat(judged, { seconds: 5 });
    while (spawned.length === 0) await new Promise((next) => setImmediate(next));
    // 5 seconds for each of two attempts and for the judges, plus 60.
    await vi.advanceTimersByTimeAsync(74_000);
    expect(spawned[0]!.child.killed).toBe(false);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(spawned[0]!.child.killed).toBe(true);

    const run = await running;
    if (run.status === "failed") expect(run.reason).toContain("after 75 seconds");
  });

  it("allows a single time limit when the schedule is given and only judges are assigned", async () => {
    fakeScript(`setInterval(() => undefined, 1000);`);
    vi.useFakeTimers({ toFake: ["setTimeout", "clearTimeout"] });
    const placements = [{ entryId: "a", challengeId: "general", roomId: "g1", slot: 0 }];
    const judged = cpsatAssignmentProblem(
      { ...inputs, tasks: [inputs.tasks[0]!] },
      placements,
      [{ id: "m1", kind: "member", challengeIds: ["general"], roomId: null }],
    );
    const running = runCpsat(judged, { seconds: 5 });
    while (spawned.length === 0) await new Promise((next) => setImmediate(next));
    await vi.advanceTimersByTimeAsync(64_000);
    expect(spawned[0]!.child.killed).toBe(false);
    await vi.advanceTimersByTimeAsync(1_000);
    expect(spawned[0]!.child.killed).toBe(true);

    const run = await running;
    if (run.status === "failed") expect(run.reason).toContain("after 65 seconds");
  });

  it("kills a run when its signal fires, and removes the problem file", async () => {
    // Would run for the full 70 seconds if nothing stopped it.
    fakeScript(`console.error("loading"); setInterval(() => undefined, 1000);`);
    const abort = new AbortController();
    const running = runCpsat(problem, { seconds: 5, signal: abort.signal });
    while (spawned.length === 0) await new Promise((next) => setImmediate(next));
    const child = spawned[0]!.child;
    const file = spawned[0]!.args[2]!;
    expect(existsSync(file)).toBe(true);

    const started = Date.now();
    abort.abort();
    const run = await running;

    expect(Date.now() - started).toBeLessThan(5_000);
    expect(child.killed).toBe(true);
    expect(child.exitCode !== null || child.signalCode !== null).toBe(true);
    expect(run).toMatchObject({ status: "failed" });
    if (run.status === "failed") expect(run.reason).toContain("cancelled");
    expect(existsSync(file)).toBe(false);
  });

  it("does not start when its signal has already fired", async () => {
    fakeScript(reading(`answer("optimal", problem.hint);`));
    const run = await runCpsat(problem, { signal: AbortSignal.abort() });
    expect(run).toMatchObject({ status: "failed" });
    if (run.status === "failed") expect(run.reason).toContain("cancelled");
    expect(spawned).toHaveLength(0);
  });

  it("ignores a signal that fires after the run has ended", async () => {
    fakeScript(reading(`answer("optimal", problem.hint);`));
    const abort = new AbortController();
    const run = await runCpsat(problem, { signal: abort.signal });
    expect(run.status).toBe("solved");
    abort.abort();
    expect(spawned[0]!.child.killed).toBe(false);
  });
});

// The CP-SAT service (server.py on Cloud Run), with a fake fetch in its place:
// each test decides what the metadata server and the service answer.
describe("runCpsat on the CP-SAT service", () => {
  const SERVICE = "https://cpsat-abc123-uk.a.run.app";
  const printed = JSON.stringify({
    format: "query-judging-schedule-solution",
    version: 1,
    fingerprint: "fp-test",
    status: "optimal",
    relaxed: false,
    placements: (problem as { hint: unknown }).hint,
    reasons: [],
  });

  type Call = { url: string; init: RequestInit };
  const json = (body: unknown, status = 200) =>
    new Response(JSON.stringify(body), { status });
  const ended = (exitCode: number, stdout = printed, stderr = "") =>
    json({ exitCode, stdout, stderr });

  /** Fakes fetch: the metadata server gives a token, `service` answers the POST. */
  function fakeFetch(service: (call: Call) => Response | Promise<Response>) {
    const calls: Call[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (url: string | URL, init: RequestInit) => {
        const call = { url: String(url), init };
        calls.push(call);
        return call.url.startsWith("http://metadata.google.internal/")
          ? new Response("id-token\n")
          : service(call);
      }),
    );
    return calls;
  }

  beforeEach(() => {
    vi.stubEnv("JUDGING_CPSAT_URL", SERVICE);
    vi.stubEnv("JUDGING_CPSAT_PYTHON", "");
  });

  it("is available with only the URL, and ignores one it cannot use", () => {
    expect(cpsatAvailable()).toBe(true);
    for (const unusable of ["not a url", "http://cpsat.example.com", "ftp://localhost"]) {
      vi.stubEnv("JUDGING_CPSAT_URL", unusable);
      expect(cpsatAvailable()).toBe(false);
    }
    vi.stubEnv("JUDGING_CPSAT_URL", "http://127.0.0.1:8080");
    expect(cpsatAvailable()).toBe(true);
  });

  it("signs in with an identity token for the service and posts the problem", async () => {
    const calls = fakeFetch(() => ended(0, printed, "strict: full cross-building breaks\n"));

    const run = await runCpsat(problem);

    expect(run).toMatchObject({
      status: "solved",
      solution: printed,
      log: ["strict: full cross-building breaks"],
    });
    const [token, post] = calls;
    expect(token!.url).toBe(
      "http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/identity?audience=" +
        encodeURIComponent(SERVICE),
    );
    expect(token!.init.headers).toEqual({ "Metadata-Flavor": "Google" });
    expect(post!.url).toBe(`${SERVICE}/solve?seconds=20`);
    expect(post!.init).toMatchObject({
      method: "POST",
      body: JSON.stringify(problem),
      headers: { Authorization: "Bearer id-token", "Content-Type": "application/json" },
    });
    // The answer is read like an upload.
    expect(readCpsatSolution(inputs, "fp-test", run.status === "solved" ? run.solution : "")).toMatchObject({
      ok: true,
      score: [2, 0, 4, 0, -2],
    });
    expect(spawned).toHaveLength(0);
  });

  it("uses the service rather than a Python on this server when both are set", async () => {
    vi.stubEnv("JUDGING_CPSAT_PYTHON", process.execPath);
    fakeFetch(() => ended(0));
    expect(await runCpsat(problem)).toMatchObject({ status: "solved" });
    expect(spawned).toHaveLength(0);
  });

  it("keeps the time limit between 5 and 60 seconds", async () => {
    const calls = fakeFetch(() => ended(0));
    await runCpsat(problem, { seconds: 1 });
    await runCpsat(problem, { seconds: 600 });
    expect(calls.filter((c) => c.init.method === "POST").map((c) => c.url)).toEqual([
      `${SERVICE}/solve?seconds=5`,
      `${SERVICE}/solve?seconds=60`,
    ]);
  });

  it("reads each way the script ended as a local run is read", async () => {
    fakeFetch(() => ended(2, JSON.stringify({ status: "infeasible" })));
    expect(await runCpsat(problem)).toMatchObject({ status: "infeasible" });

    fakeFetch(() => ended(3, "{}"));
    expect(await runCpsat(problem)).toMatchObject({ status: "timedOut" });

    fakeFetch(() => ended(1, "", "cannot read stdin: bad input\n"));
    const failed = await runCpsat(problem);
    expect(failed).toMatchObject({ status: "failed", log: ["cannot read stdin: bad input"] });
    if (failed.status === "failed") {
      expect(failed.reason).toBe("CP-SAT stopped with exit code 1.\ncannot read stdin: bad input");
    }
  });

  it("says what went wrong when the service does not answer with a run", async () => {
    const reason = async () => {
      const run = await runCpsat(problem);
      if (run.status !== "failed") throw new Error("should have failed");
      return run.reason;
    };

    fakeFetch(() => json({ error: "forbidden" }, 403));
    expect(await reason()).toContain("roles/run.invoker");

    fakeFetch(() => json({ error: "The problem is over 8388608 bytes." }, 413));
    expect(await reason()).toBe(
      "The CP-SAT service answered HTTP 413: The problem is over 8388608 bytes.",
    );

    fakeFetch(() => new Response("<html>Bad gateway</html>", { status: 502 }));
    expect(await reason()).toBe("The CP-SAT service answered HTTP 502.");

    fakeFetch(() => json({ unexpected: true }));
    expect(await reason()).toContain("cannot read");

    fakeFetch(() => {
      throw new Error("connect ECONNREFUSED");
    });
    expect(await reason()).toBe("The CP-SAT service could not be reached: connect ECONNREFUSED");
  });

  it("fails clearly when there is no metadata server to sign in with", async () => {
    const noMetadata = vi.fn(async () => {
      throw new Error("getaddrinfo ENOTFOUND metadata.google.internal");
    });
    vi.stubGlobal("fetch", noMetadata);
    const run = await runCpsat(problem);
    expect(run).toMatchObject({ status: "failed" });
    if (run.status === "failed") expect(run.reason).toContain("identity token");
    // It never got as far as the service.
    expect(noMetadata).toHaveBeenCalledOnce();
  });

  it("posts to a local service without signing in", async () => {
    vi.stubEnv("JUDGING_CPSAT_URL", "http://127.0.0.1:8080");
    const calls = fakeFetch(() => ended(0));
    expect(await runCpsat(problem)).toMatchObject({ status: "solved" });
    expect(calls).toHaveLength(1);
    expect(calls[0]!.url).toBe("http://127.0.0.1:8080/solve?seconds=20");
    expect(calls[0]!.init.headers).toEqual({ "Content-Type": "application/json" });
  });

  // A fetch that waits until it is told to stop, as one with a signal does.
  const hanging = () =>
    fakeFetch(
      ({ init }) =>
        new Promise<Response>((_, reject) =>
          init.signal!.addEventListener("abort", () => reject(init.signal!.reason)),
        ),
    );

  it("waits as long as a local run may last, plus 30 seconds for the service to start", async () => {
    const limits: number[] = [];
    let timeout = new AbortController();
    vi.spyOn(AbortSignal, "timeout").mockImplementation((ms) => {
      limits.push(ms);
      timeout = new AbortController();
      return timeout.signal;
    });
    const calls = hanging();
    const posted = async (count: number) => {
      while (calls.filter((c) => c.init.method === "POST").length < count) {
        await new Promise((next) => setImmediate(next));
      }
    };

    // Two attempts and 60 seconds to start, then the 30.
    const running = runCpsat(problem, { seconds: 5 });
    await posted(1);
    expect(limits).toEqual([100_000]);
    timeout.abort();
    const run = await running;
    expect(run.status).toBe("failed");
    if (run.status === "failed") expect(run.reason).toContain("after 100 seconds");

    // One more attempt when it also assigns judges.
    const judged = cpsatProblem(inputs, "fp-test", undefined, [
      { id: "m1", kind: "member", challengeIds: ["general", "sp1"], roomId: null },
    ]);
    const again = runCpsat(judged, { seconds: 5 });
    await posted(2);
    expect(limits).toEqual([100_000, 105_000]);
    timeout.abort();
    await again;
  });

  it("stops waiting when its signal fires, and not before it starts when it already has", async () => {
    const calls = hanging();
    const controller = new AbortController();
    const running = runCpsat(problem, { signal: controller.signal });
    while (calls.filter((c) => c.init.method === "POST").length === 0) {
      await new Promise((next) => setImmediate(next));
    }
    controller.abort();
    expect(await running).toMatchObject({
      status: "failed",
      reason: "CP-SAT was cancelled before it finished.",
    });

    expect(await runCpsat(problem, { signal: AbortSignal.abort() })).toMatchObject({
      status: "failed",
      reason: "CP-SAT was cancelled before it finished.",
    });
    expect(calls).toHaveLength(2);
  });
});

// The same against a running server.py, when one is at hand (no sign-in on a
// local address):
//   python -I packages/api/scripts/judging-schedule/server.py   (PORT=8080)
//   CPSAT_TEST_URL=http://127.0.0.1:8080 npx vitest run <this file>
// oxlint-disable-next-line turbo/no-undeclared-env-vars
const realService = process.env.CPSAT_TEST_URL;

describe.runIf(realService)("runCpsat on a running server.py", () => {
  it("solves the bundled example", { timeout: 60_000 }, async () => {
    vi.stubEnv("JUDGING_CPSAT_URL", realService!);
    const example = JSON.parse(
      readFileSync(
        fileURLToPath(
          new URL("../../../../scripts/judging-schedule/example-problem.json", import.meta.url),
        ),
        "utf8",
      ),
    );
    const run = await runCpsat(example, { seconds: 5 });
    expect(run).toMatchObject({ status: "solved" });
    if (run.status !== "solved") return;
    const exampleInputs: PlanInputs = {
      rooms: example.rooms.map((r: PlanInputs["rooms"][number]) => ({
        id: r.id,
        challengeId: r.challengeId,
        buildingId: r.buildingId,
      })),
      tasks: example.tasks,
      slots: example.slotCount,
      sameGap: example.sameGap,
      crossGap: example.crossGap,
    };
    expect(readCpsatSolution(exampleInputs, example.fingerprint, run.solution)).toMatchObject({
      ok: true,
    });
  });
});

// The real thing, when a Python with OR-Tools is at hand:
//   CPSAT_TEST_PYTHON=/path/to/python npx vitest run <this file>
// oxlint-disable-next-line turbo/no-undeclared-env-vars
const realPython = process.env.CPSAT_TEST_PYTHON;

describe.runIf(realPython)("runCpsat with cpsat.py", () => {
  it("solves the bundled example", { timeout: 60_000 }, async () => {
    vi.stubEnv("JUDGING_CPSAT_PYTHON", realPython!);
    vi.stubEnv("JUDGING_CPSAT_SCRIPT", "");
    const example = JSON.parse(
      readFileSync(
        fileURLToPath(
          new URL("../../../../scripts/judging-schedule/example-problem.json", import.meta.url),
        ),
        "utf8",
      ),
    );
    const run = await runCpsat(example, { seconds: 5 });
    expect(run).toMatchObject({ status: "solved" });
    if (run.status !== "solved") return;

    const exampleInputs: PlanInputs = {
      rooms: example.rooms.map((r: PlanInputs["rooms"][number]) => ({
        id: r.id,
        challengeId: r.challengeId,
        buildingId: r.buildingId,
      })),
      tasks: example.tasks,
      slots: example.slotCount,
      sameGap: example.sameGap,
      crossGap: example.crossGap,
    };
    expect(readCpsatSolution(exampleInputs, example.fingerprint, run.solution)).toMatchObject({
      ok: true,
    });
  });

  it("assigns judges to the bundled example", { timeout: 120_000 }, async () => {
    vi.stubEnv("JUDGING_CPSAT_PYTHON", realPython!);
    vi.stubEnv("JUDGING_CPSAT_SCRIPT", "");
    const example = JSON.parse(
      readFileSync(
        fileURLToPath(
          new URL("../../../../scripts/judging-schedule/example-problem.json", import.meta.url),
        ),
        "utf8",
      ),
    );
    const exampleInputs: PlanInputs = {
      rooms: example.rooms.map((r: PlanInputs["rooms"][number]) => ({
        id: r.id,
        challengeId: r.challengeId,
        buildingId: r.buildingId,
      })),
      tasks: example.tasks,
      slots: example.slotCount,
      sameGap: example.sameGap,
      crossGap: example.crossGap,
    };
    const everything = [...new Set(example.tasks.map((t: { challengeId: string }) => t.challengeId))];
    const judges = Array.from({ length: 8 }, (_, n) => ({
      id: `judge-${n}`,
      kind: "member" as const,
      challengeIds: everything as string[],
      roomId: null,
    }));

    const run = await runCpsat(
      cpsatProblem(exampleInputs, example.fingerprint, undefined, judges),
      { seconds: 5 },
    );
    expect(run).toMatchObject({ status: "solved" });
    if (run.status !== "solved") return;
    const read = readCpsatSolution(exampleInputs, example.fingerprint, run.solution, judges);
    expect(read).toMatchObject({ ok: true, judging: { source: "cp-sat" } });
    if (!read.ok) return;

    // Then the same schedule again, only the judges: one assignment is kept.
    const keep = read.judging.assignments.slice(0, 1);
    const again = await runCpsat(
      cpsatAssignmentProblem(exampleInputs, read.placements, judges, keep),
      { seconds: 5 },
    );
    expect(again).toMatchObject({ status: "solved" });
    if (again.status !== "solved") return;
    const assigned = readCpsatAssignments(
      exampleInputs,
      read.placements,
      judges,
      keep,
      again.solution,
    );
    expect(assigned).toMatchObject({ ok: true });
    if (assigned.ok) {
      expect(assigned.assignments).toEqual(expect.arrayContaining(keep));
      expect(assigned.assignments).toHaveLength(read.placements.length);
    }
  });
});
