import { spawn } from "node:child_process";
import { existsSync } from "node:fs";
import { mkdtemp, rm, writeFile } from "node:fs/promises";
import { availableParallelism, tmpdir } from "node:os";
import { dirname, join, resolve } from "node:path";
import { z } from "zod";

// Runs the CP-SAT script on this server, for hosts that have a Python with
// OR-Tools, so an organiser does not have to download the problem and run it
// on a laptop. It is the same script fed the same problem file, and what it
// prints is read exactly like an upload (readCpsatSolution, or
// readCpsatAssignments when only the judges are assigned): this file only
// starts the process and reports how it ended, it never decides whether a
// schedule is good.
//
//   JUDGING_CPSAT_PYTHON  the Python to run it with: a command ("python3")
//                         or a path. Unset means CP-SAT is unavailable here,
//                         unless JUDGING_CPSAT_URL is set.
//   JUDGING_CPSAT_SCRIPT  where cpsat.py is. By default, the first
//                         packages/api/scripts/judging-schedule/cpsat.py found
//                         walking up from the working directory (Next runs
//                         from sites/mainweb, tests from the repo root).
//   JUDGING_CPSAT_URL     a CP-SAT service to post the problem to instead, for
//                         hosts with no Python of their own: App Hosting
//                         builds a Node-only container, so production runs
//                         packages/api/scripts/judging-schedule/server.py as a
//                         private Cloud Run service. It wins over
//                         JUDGING_CPSAT_PYTHON when both are set.

const METADATA_IDENTITY =
  "http://metadata.google.internal/computeMetadata/v1/instance/service-accounts/default/identity";

const SCRIPT_IN_REPO = join("packages", "api", "scripts", "judging-schedule", "cpsat.py");

export const CPSAT_UNAVAILABLE =
  "CP-SAT is not installed on this server. Download the problem and run the script instead.";

/** Extra seconds the portal waits for the service, for a cold start and the network. */
const REMOTE_EXTRA_SECONDS = 30;

/** CP-SAT's time limit for each attempt (strict, then relaxed), in seconds. */
export const CPSAT_SECONDS = { min: 5, max: 60, default: 20 } as const;

/** Lines of the script's log kept for error messages. */
const LOG_LINES = 20;

/**
 * How many times the script may use its whole time limit on `problem`: twice
 * to place the presentations (strict, then relaxed) unless the schedule is
 * given, and once more to assign judges when there are any.
 */
function timeLimits(problem: unknown): number {
  const shape = problem as { judges?: unknown; placements?: unknown } | null;
  const judged = Array.isArray(shape?.judges) && shape.judges.length > 0;
  return (Array.isArray(shape?.placements) ? 0 : 2) + (judged ? 1 : 0);
}

/** How long a run may last before it is stopped: its time limits, and 60 to start and build. */
const killAfterOf = (seconds: number, problem: unknown) =>
  seconds * timeLimits(problem) + 60;

/** The last lines of a script's log, for error messages. */
const lastLines = (text: string) =>
  text
    .split(/\r?\n/)
    .filter((line) => line.trim() !== "")
    .slice(-LOG_LINES);

/** How cpsat.py exited: 0 a schedule, 2 proof that none exists, 3 out of time. */
const statusOfExit = (code: number | null) =>
  code === 0 ? "solved" : code === 2 ? "infeasible" : code === 3 ? "timedOut" : null;

/** 1 is bad input or a broken install; anything else is a crash. */
const stoppedWith = (how: string, lines: string[]) =>
  `CP-SAT stopped with ${how}.${lines.length > 0 ? `\n${lines.join("\n")}` : ""}`;

type Command = { python: string; script: string };

let probe: { env: string; command: Command | null } | undefined;

/**
 * The Python and script to run, or null when CP-SAT is unavailable. Found
 * once per process (again only if the variables change, as tests do) and
 * without starting Python, so asking costs nothing.
 */
function cpsatCommand(): Command | null {
  // Settings of the running server; nothing turbo builds depends on them.
  // oxlint-disable-next-line turbo/no-undeclared-env-vars
  const python = process.env.JUDGING_CPSAT_PYTHON?.trim() ?? "";
  // oxlint-disable-next-line turbo/no-undeclared-env-vars
  const configured = process.env.JUDGING_CPSAT_SCRIPT?.trim() ?? "";
  const env = `${python}\n${configured}`;
  if (probe?.env !== env) {
    // Ignored by the bundler: a runtime path would make it trace the whole
    // repo into the server output. next.config.mjs includes cpsat.py instead.
    const script = !python
      ? null
      : configured
        ? resolve(/* turbopackIgnore: true */ configured)
        : findScript();
    probe = {
      env,
      command: script && existsSync(script) ? { python, script } : null,
    };
  }
  return probe.command;
}

function findScript(): string | null {
  for (let dir = process.cwd(); ; dir = dirname(dir)) {
    const candidate = join(/* turbopackIgnore: true */ dir, SCRIPT_IN_REPO);
    if (existsSync(candidate)) return candidate;
    if (dirname(dir) === dir) return null;
  }
}

/**
 * The CP-SAT service to post to, or null. Only https is accepted, and http on
 * this machine, where there is no Cloud Run to sign in to. Read each time:
 * it costs nothing.
 */
function remoteUrl(): URL | null {
  // Settings of the running server; nothing turbo builds depends on them.
  // oxlint-disable-next-line turbo/no-undeclared-env-vars
  const raw = process.env.JUDGING_CPSAT_URL?.trim();
  if (!raw) return null;
  try {
    const url = new URL(raw);
    const here = url.hostname === "localhost" || url.hostname === "127.0.0.1";
    return url.protocol === "https:" || (url.protocol === "http:" && here) ? url : null;
  } catch {
    return null;
  }
}

/** Whether this server can run CP-SAT: itself, or through the service. */
export function cpsatAvailable(): boolean {
  return (remoteUrl() ?? cpsatCommand()) !== null;
}

type CpsatRun =
  | {
      /**
       * How cpsat.py exited: 0 a schedule, 2 proof that none exists, 3 out of
       * time before finding one. It prints a solution file in all three.
       */
      status: "solved" | "infeasible" | "timedOut";
      /** What it printed. Untrusted: read it with readCpsatSolution. */
      solution: string;
      /** The end of its log (stderr). */
      log: string[];
    }
  | { status: "failed"; reason: string; log: string[] };

const cancelled = (log: string[] = []): CpsatRun => ({
  status: "failed",
  reason: "CP-SAT was cancelled before it finished.",
  log,
});

/**
 * Runs cpsat.py on `problem` (a cpsatProblem) and waits for it: on the CP-SAT
 * service when JUDGING_CPSAT_URL is set, here otherwise. Either way the
 * solution comes back as the script printed it, with how it exited. CP-SAT
 * stops itself at its time limit; the run is stopped if it is still going well
 * past that, or as soon as `signal` fires (the request that asked for it went
 * away).
 */
export async function runCpsat(
  problem: unknown,
  options: { seconds?: number; signal?: AbortSignal } = {},
): Promise<CpsatRun> {
  const target = remoteUrl() ?? cpsatCommand();
  if (!target) return { status: "failed", reason: CPSAT_UNAVAILABLE, log: [] };
  const { signal } = options;
  if (signal?.aborted) return cancelled();
  const seconds = Math.min(
    CPSAT_SECONDS.max,
    Math.max(CPSAT_SECONDS.min, Math.round(options.seconds ?? CPSAT_SECONDS.default)),
  );
  return target instanceof URL
    ? runRemote(target, problem, seconds, signal)
    : runLocal(target, problem, seconds, signal);
}

/** What the service sends back: how cpsat.py exited, what it printed, the end of its log. */
const serviceAnswer = z.object({
  exitCode: z.number().int(),
  stdout: z.string(),
  stderr: z.string(),
});

const safeJson = (text: string): unknown => {
  try {
    return JSON.parse(text);
  } catch {
    return null;
  }
};

/**
 * Posts `problem` to the CP-SAT service (server.py on Cloud Run), which runs
 * cpsat.py with the same time limit, and reads the answer as a local run is
 * read. The service is private: this server's service account signs in with
 * an identity token for the service's address from the metadata server. A
 * local address has no Cloud Run in front of it, so it gets none.
 */
async function runRemote(
  url: URL,
  problem: unknown,
  seconds: number,
  signal?: AbortSignal,
): Promise<CpsatRun> {
  const waitSeconds = killAfterOf(seconds, problem) + REMOTE_EXTRA_SECONDS;
  const timeout = AbortSignal.timeout(waitSeconds * 1000);
  const stop = signal ? AbortSignal.any([signal, timeout]) : timeout;
  const failed = (reason: string): CpsatRun => ({ status: "failed", reason, log: [] });
  const message = (error: unknown) => (error instanceof Error ? error.message : String(error));

  try {
    const headers: Record<string, string> = { "Content-Type": "application/json" };
    if (url.protocol === "https:") {
      const audience = encodeURIComponent(url.origin);
      const token = await fetch(`${METADATA_IDENTITY}?audience=${audience}`, {
        headers: { "Metadata-Flavor": "Google" },
        signal: stop,
      }).catch((error: unknown) => {
        if (stop.aborted) throw error;
        return null;
      });
      if (!token?.ok) {
        return failed(
          "This server could not get an identity token for the CP-SAT service from the Google metadata server.",
        );
      }
      headers.Authorization = `Bearer ${(await token.text()).trim()}`;
    }

    const response = await fetch(`${url.origin}/solve?seconds=${seconds}`, {
      method: "POST",
      headers,
      body: JSON.stringify(problem),
      signal: stop,
    });
    const text = await response.text();
    if (response.status === 401 || response.status === 403) {
      return failed(
        `The CP-SAT service refused this server (HTTP ${response.status}). Its service account needs roles/run.invoker on the service.`,
      );
    }
    if (!response.ok) {
      const sent = z.object({ error: z.string() }).safeParse(safeJson(text));
      return failed(
        `The CP-SAT service answered HTTP ${response.status}${sent.success ? `: ${sent.data.error}` : "."}`,
      );
    }
    const answer = serviceAnswer.safeParse(safeJson(text));
    if (!answer.success) {
      return failed("The CP-SAT service sent an answer this server cannot read.");
    }

    const { exitCode, stdout, stderr } = answer.data;
    const log = lastLines(stderr);
    const status = statusOfExit(exitCode);
    if (status) return { status, solution: stdout, log };
    return { status: "failed", reason: stoppedWith(`exit code ${exitCode}`, log), log };
  } catch (error) {
    if (signal?.aborted) return cancelled();
    if (timeout.aborted) {
      return failed(
        `CP-SAT was still running after ${waitSeconds} seconds, so this server stopped waiting. Download the problem and run the script instead.`,
      );
    }
    return failed(`The CP-SAT service could not be reached: ${message(error)}`);
  }
}

/**
 * Runs cpsat.py here. The problem goes in as a file, as when an organiser
 * runs the script; the process is killed if it is still running well past its
 * time limit, or as soon as `signal` fires.
 */
async function runLocal(
  command: Command,
  problem: unknown,
  seconds: number,
  signal?: AbortSignal,
): Promise<CpsatRun> {
  const workers = Math.min(4, availableParallelism());
  // Up to two attempts of `seconds` each, and one more for the judges.
  // Starting Python, loading OR-Tools and building the model for each attempt
  // come on top and do not depend on `seconds`: on a busy machine they took
  // close to 30 seconds for a 2,000-presentation edition, so the margin leaves
  // room for twice that.
  const killAfter = killAfterOf(seconds, problem);

  // A directory of its own, so two runs at once never share a file.
  const dir = await mkdtemp(join(tmpdir(), "cpsat-"));
  try {
    const file = join(dir, "problem.json");
    await writeFile(file, JSON.stringify(problem));
    return await new Promise<CpsatRun>((done) => {
      // It may have fired while the file was being written.
      if (signal?.aborted) return done(cancelled());
      const child = spawn(
        command.python,
        ["-I", command.script, file, "--time-limit", String(seconds), "--workers", String(workers)],
        { stdio: ["ignore", "pipe", "pipe"], windowsHide: true },
      );
      const stdout: Buffer[] = [];
      let stderr = "";
      let killed = false;
      let aborted = false;
      let settled = false;

      const timer = setTimeout(() => {
        killed = true;
        child.kill("SIGKILL");
      }, killAfter * 1000);
      // The run settles once the process has exited (close), not when it is
      // told to, so the temp directory is never removed from under it.
      const onAbort = () => {
        aborted = true;
        child.kill("SIGKILL");
      };
      signal?.addEventListener("abort", onAbort, { once: true });
      const finish = (run: CpsatRun) => {
        if (settled) return;
        settled = true;
        clearTimeout(timer);
        signal?.removeEventListener("abort", onAbort);
        done(run);
      };
      const log = () => lastLines(stderr);

      child.stdout.on("data", (chunk: Buffer) => stdout.push(chunk));
      child.stderr.setEncoding("utf8");
      child.stderr.on("data", (chunk: string) => {
        // Only the end is ever shown.
        stderr = (stderr + chunk).slice(-16_384);
      });

      child.on("error", (error) =>
        finish({
          status: "failed",
          reason: `CP-SAT could not start (${command.python}): ${error.message}`,
          log: log(),
        }),
      );
      child.on("close", (code, exitSignal) => {
        if (aborted) return finish(cancelled(log()));
        if (killed) {
          return finish({
            status: "failed",
            reason: `CP-SAT was still running after ${killAfter} seconds, so the server stopped it. Download the problem and run the script instead.`,
            log: log(),
          });
        }
        const status = statusOfExit(code);
        if (status) {
          return finish({ status, solution: Buffer.concat(stdout).toString("utf8"), log: log() });
        }
        const how = code === null ? `signal ${exitSignal}` : `exit code ${code}`;
        const lines = log();
        finish({ status: "failed", reason: stoppedWith(how, lines), log: lines });
      });
    });
  } finally {
    // A file left in the temp directory harms nothing, so a failed cleanup
    // never replaces the run's result.
    await rm(dir, { recursive: true, force: true }).catch(() => undefined);
  }
}
