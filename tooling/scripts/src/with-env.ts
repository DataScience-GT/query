/**
 * Run a command with the root .env loaded, so the Go server sees the same
 * DATABASE_URL that `pnpm local:up` wrote there. It reads the process
 * environment only, and the root .env is not loaded for it any other way.
 *
 *   node tooling/scripts/src/with-env.ts go run ./cmd/server
 *
 * A variable already set wins, as with dotenv. A missing .env is fine.
 */
import { spawnSync } from "node:child_process";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "../../..");
try {
  process.loadEnvFile(resolve(root, ".env"));
} catch (err) {
  if ((err as NodeJS.ErrnoException).code !== "ENOENT") throw err;
}

const [command, ...args] = process.argv.slice(2);
const { status } = spawnSync(command, args, { stdio: "inherit" });
process.exit(status ?? 1);
