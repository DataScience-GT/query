/**
 * One entry point for the local test environment.
 *
 *   pnpm local:up       env files, containers, schema, seed data (needs Go)
 *   pnpm local:up db    same, but start only the named compose services
 *   pnpm local:down     stop the containers, keep the data
 *   pnpm local:reset    stop them and delete the data (next local:up starts clean)
 *
 * See docker/compose.local.yml and docs/getting-started.md.
 */
import { spawnSync } from "node:child_process";
import { copyFileSync, existsSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
const backend = resolve(root, "sites/backend");
// CI adds a faster, non-durable Postgres (docker/compose.ci.yml). Every compose
// call must use the same files, or compose sees a config change and recreates
// the container.
const compose = [
  "docker",
  "compose",
  "-f",
  "docker/compose.local.yml",
  ...(process.env.CI ? ["-f", "docker/compose.ci.yml"] : []),
];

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

// Next.js reads sites/mainweb/.env.local, queryctl reads the root .env through
// the environment (see up below). Existing files are never overwritten. CI sets
// what it needs per step, and a generated .env.local would point its build at
// the test database.
function ensureEnvFiles() {
  if (process.env.CI) return;
  for (const target of [".env", "sites/mainweb/.env.local"]) {
    if (existsSync(resolve(root, target))) continue;
    copyFileSync(resolve(root, ".env.example"), resolve(root, target));
    console.log(`Created ${target} from .env.example`);
  }
}

const [command, ...services] = process.argv.slice(2);

if (command === "up") {
  ensureEnvFiles();
  // Before anything starts: a .env that points at a hosted database stops here.
  run(["node", "tooling/scripts/src/guard-local.ts"]);
  // queryctl loads no .env file, so hand it the root one. A variable already set
  // wins, as with dotenv.
  const rootEnv = resolve(root, ".env");
  if (existsSync(rootEnv)) process.loadEnvFile(rootEnv);
  run([...compose, "up", "-d", "--wait", ...services]);
  run(["go", "run", "./cmd/queryctl", "migrate", "up"], backend);
  run(["go", "run", "./cmd/queryctl", "seed"], backend);
  console.log(`
Local environment is up.
  pnpm dev                web on http://localhost:3001
  Mailpit inbox           http://localhost:8025  (sign-in codes land here)
  Sign in as              admin@example.test
`);
} else if (command === "down" || command === "reset") {
  run([...compose, "down", ...(command === "reset" ? ["--volumes"] : [])]);
} else {
  console.error("Usage: node tooling/scripts/src/local.ts up [service...]|down|reset");
  process.exit(1);
}
