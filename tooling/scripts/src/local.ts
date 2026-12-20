/**
 * One entry point for the local test environment.
 *
 *   pnpm local:up       env files, database, mail catcher, schema, seed data (needs Go)
 *   pnpm local:down     stop the mail catcher, keep the database
 *   pnpm local:reset    also drop the database (next local:up starts clean)
 *
 * The database is a PGBoxDB database (https://pgboxdb.com), not a container. See
 * docker/compose.local.yml for the mail catcher and docs/getting-started.md.
 */
import { spawnSync } from "node:child_process";
import {
  copyFileSync,
  constants,
  readFileSync,
  writeFileSync,
} from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { violations } from "./guard-local.ts";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
const backend = resolve(root, "apps/api");
// Long-lived, so the seed data survives a reboot. PGBoxDB only expires
// databases that were created with a TTL.
const dbName = "query_local";
const mailCompose = ["docker", "compose", "-f", "docker/compose.local.yml"];
// PGBoxDB ships Linux and macOS binaries only. On Windows it runs inside WSL
// and serves 127.0.0.1, which Windows reaches too. A login shell finds the
// ~/.local/bin that the installer adds to PATH.
const pgboxdb = (args: string) =>
  process.platform === "win32"
    ? `wsl -e bash -lc "pgboxdb ${args}"`
    : `pgboxdb ${args}`;

function run(command: string[], cwd = root) {
  // One command string: passing args alongside shell: true is deprecated, and
  // the shell is what finds pnpm.cmd on Windows.
  const { status } = spawnSync(command.join(" "), {
    cwd,
    stdio: "inherit",
    shell: true,
  });
  if (status !== 0) process.exit(status ?? 1);
}

// Run a PGBoxDB command and return its trimmed stdout. A failure is returned,
// not fatal, so each caller decides how to report it.
function box(args: string) {
  const { status, stdout, stderr } = spawnSync(pgboxdb(args), {
    cwd: root,
    encoding: "utf8",
    shell: true,
  });
  return { ok: status === 0, out: stdout.trim(), err: stderr.trim() };
}

// Start the runtime, create the database when it is missing, and return its URL.
// Both steps are safe to repeat, and neither touches data that is already there.
function databaseUrl() {
  const started = box("start");
  if (!started.ok) {
    console.error(
      `Could not start PGBoxDB: ${started.err || started.out || "pgboxdb not found"}\nInstall it with \`npm i -g pgboxdb\` (inside WSL on Windows). See docs/getting-started.md.`,
    );
    process.exit(1);
  }
  if (!box("ls").out.split(/\s+/).includes(dbName)) {
    const created = box(`create ${dbName}`);
    if (!created.ok) {
      console.error(`Could not create ${dbName}: ${created.err}`);
      process.exit(1);
    }
  }
  const printed = box(`url ${dbName}`);
  // The URL carries a password, so no message below prints it.
  const url = printed.ok
    ? printed.out.split(/\s+/).find((word) => {
        try {
          return ["postgres:", "postgresql:"].includes(new URL(word).protocol);
        } catch {
          return false;
        }
      })
    : undefined;
  if (!url) {
    console.error(`pgboxdb url ${dbName} did not print a Postgres URL.`);
    process.exit(1);
  }
  // The guard ran before this URL existed, so check it here, before any file
  // is written.
  if (violations({ DATABASE_URL: url }, ["db"]).length) {
    console.error(`The PGBoxDB URL for ${dbName} is not a local database.`);
    process.exit(1);
  }
  return url;
}

// Point DATABASE_URL in an env file at the PGBoxDB database. The file is
// gitignored; PGBoxDB generates the password, so it cannot live in .env.example.
function setDatabaseUrl(file: string, url: string) {
  const path = resolve(root, file);
  let text: string;
  try {
    text = readFileSync(path, "utf8");
  } catch (err) {
    if ((err as NodeJS.ErrnoException).code === "ENOENT") return;
    throw err;
  }
  writeFileSync(path, text.replace(/^DATABASE_URL=.*$/m, () => `DATABASE_URL=${url}`));
}

// Next.js reads apps/web/.env.local, queryctl reads the root .env through
// the environment (see up below). Existing files are never overwritten. CI sets
// what it needs per step, and a generated .env.local would point its build at
// the test database.
function ensureEnvFiles() {
  if (process.env.CI) return;
  for (const target of [".env", "apps/web/.env.local"]) {
    try {
      // COPYFILE_EXCL fails when the target exists, so the check and the copy
      // are one step.
      copyFileSync(
        resolve(root, ".env.example"),
        resolve(root, target),
        constants.COPYFILE_EXCL,
      );
      console.log(`Created ${target} from .env.example`);
    } catch (err) {
      if ((err as NodeJS.ErrnoException).code !== "EEXIST") throw err;
    }
  }
}

const [command] = process.argv.slice(2);

if (command === "up") {
  ensureEnvFiles();
  // Before anything starts: a .env that points at a hosted database stops here.
  run(["node", "tooling/scripts/src/guard-local.ts"]);
  // CI brings up its own Postgres (docker/compose.ci.yml) and sets DATABASE_URL
  // per step, and has no PGBoxDB or use for a mail catcher.
  if (!process.env.CI) {
    const url = databaseUrl();
    for (const file of [".env", "apps/web/.env.local"]) setDatabaseUrl(file, url);
    process.env.DATABASE_URL = url;
    // Sign-in codes are emailed, so without Mailpit nobody can log in. The
    // database does not need it, so a missing Docker only costs the inbox.
    const mail = spawnSync(mailCompose.concat("up", "-d", "--wait").join(" "), {
      cwd: root,
      stdio: "inherit",
      shell: true,
    });
    if (mail.status !== 0) {
      console.warn("Mailpit did not start (is Docker running?). Sign-in codes will not be delivered.");
    }
  }
  // queryctl loads no .env file, so hand it the root one. A variable already set
  // wins, as with dotenv.
  const rootEnv = resolve(root, ".env");
  try {
    process.loadEnvFile(rootEnv);
  } catch (err) {
    if ((err as NodeJS.ErrnoException).code !== "ENOENT") throw err;
  }
  run(["go", "run", "./cmd/queryctl", "migrate", "up"], backend);
  run(["go", "run", "./cmd/queryctl", "seed"], backend);
  console.log(`
Local environment is up.
  pnpm dev                web on http://localhost:3001
  Mailpit inbox           http://localhost:8025  (sign-in codes land here)
  Sign in as              admin@example.test
`);
} else if (command === "down" || command === "reset") {
  spawnSync(mailCompose.concat("down").join(" "), {
    cwd: root,
    stdio: "inherit",
    shell: true,
  });
  if (command === "reset") box(`drop ${dbName} --force`);
} else {
  console.error("Usage: node tooling/scripts/src/local.ts up|down|reset");
  process.exit(1);
}
