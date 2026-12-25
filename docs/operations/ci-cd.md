# CI/CD

All workflows live in `.github/workflows/`.

## Pipeline

`ci.yml` is the one CI/CD pipeline, on every PR and every push to `main`/`dev`:

1. `check`, `test` and `build` run in parallel with the Go backend's four jobs, so a run takes as long as the slowest rather than their sum. The first three each have their own checkout and `pnpm install --frozen-lockfile` (Node from `.nvmrc`; pnpm from `packageManager`, unpinned in the workflow so it cannot drift).
   - `check` — `turbo boundaries`, then `turbo run lint typecheck`.
   - `test` — `pnpm test` split in two with vitest `--shard`, each half on its own runner with its own database.
   - `build` — `turbo run build`, then uploads `apps/hacklytics-2027/out` (artifact `hacklytics-out`).
   - `go` (Go test, four shards) — `go test -race` in `apps/api`, the packages split round-robin across four runners, each against its own `postgres:18.6` service container with fsync off. The tests make a database each from a template. Vet and type checks are `go-lint`'s (golangci-lint runs govet).
   - `go-lint` (Go lint) — `golangci-lint`, `govulncheck`, and a check that `sqlc generate` leaves `internal/dbq` unchanged.
   - `contract` (Contract is generated) — regenerating `packages/contract` leaves the working tree clean.
   - `docker` (Docker image) — builds the `apps/api` image with Buildx, layers cached in the Actions cache (scope `backend`), starts it and waits for `/healthz` to answer `ok`.
2. `verify` — named `Lint, typecheck, test, build`. It waits for every job above and fails unless every required job succeeded, so a failed or cancelled job cannot read as a pass (jobs intentionally skipped by `changes` on a PR are accepted only when their flag is `false`). This is the check the branch rulesets require; keep the name.
3. `preview-hacklytics` — PRs from this repo (not forks, not Dependabot): deploys that build to Firebase Hosting channel `pr-N`.
4. `deploy-hacklytics` — push to `main` only: deploys the same build to the live `hacklytics` target.
5. `deploy-backend` — push to `main` only, and only when `apps/api` or `ci.yml` changed since the previous `main` run (always when that run did not pass): ships the Go service to Cloud Run (project `dsgt-website`, region `us-east4`). A second push waits for the first rather than cancelling it (`concurrency: deploy-backend`), because cancelling would leave the service on an older image than the schema. In order:
   - Authenticates with Workload Identity Federation: GitHub's OIDC token for the run is traded for the deploy service account's short-lived credential, using the repository variables `GCP_WORKLOAD_IDENTITY_PROVIDER` and `GCP_DEPLOY_SERVICE_ACCOUNT`. No key exists, and the provider accepts only `main`.
   - Builds `apps/api` again and pushes it to Artifact Registry as `query/backend:<sha>`. It does not reuse the `docker` job's image, which was built on a runner that is gone.
   - Deploys and runs the Cloud Run job `query-migrate` from that image (`queryctl migrate up`, `DATABASE_URL` from Secret Manager, no retries), waiting for it. A failed migration stops the job before the service is touched.
   - `gcloud run deploy query-backend` with the image: private (`--no-allow-unauthenticated`), and the step sets the service's whole environment and secret list, so a variable removed from it is removed from the service.

   The one-time setup, access and size are in [Deployment](./deployment.md#go-backend--cloud-run).

### Caches

The web jobs keep three, all `actions/cache`, so nothing outside GitHub storage. Each run saves under its own sha and restores the newest, so a PR starts from the last `main` or `dev` run.

| Job | Path | Key | Why |
| --- | --- | --- | --- |
| `check` | `.turbo/cache` | `turbo-lint-<os>-<sha>` | Lint, typecheck and the packages' build replay when their inputs did not change. A few hundred KB; entries older than a week are dropped before the save. |
| `build` | `apps/web/public/photos` | hash of the source photos, `image-sizes.mjs` and `build-photos.ts` | Encoding the photos takes about 50s. No `restore-keys`: the restored files are touched so `build-photos.ts` sees them as fresh, which is only right for the exact same sources. |
| `build` | `apps/web/.next/cache` | `next-<os>-<lockfile hash>-<sha>` | Turbopack's build cache. A build after a small change compiles in about 1s instead of 27s. |

`build` runs turbo with `--no-cache`. The mainweb build changes with almost every commit, and storing its output in `.turbo/cache` once grew that cache by about 57 MB per run, to 3.6 GB, which took 34s to restore and 14s to save. Env vars hash only into `mainweb`'s `build` (`apps/web/turbo.json`) and `test`, never into lint or typecheck; the rest of the list in the root `turbo.json` is `globalPassThroughEnv`.

The Go jobs keep theirs too (`go-mod-`, `go-test-v4-<shard>-`, `go-lint-`, and a few small ones). All caches share 10 GB, and past that GitHub evicts the least recently used, so other jobs start cold. Three things keep them under it: the large Go ones are saved only by pushes to `dev` and `main`, `prune-caches` deletes all but the newest of each per-commit cache after every push, and `prune-preview-channels.yml` deletes the caches of closed PRs, on each close and daily.

If a cached build ever looks wrong, change the key prefix in `ci.yml` (for example `next-` to `next-v2-`) to start from nothing.

Each `test` job starts the test database right after checkout, in the background, from `docker/compose.ci.yml`, a Postgres container with fsync off and data on tmpfs. CI runners have no PGBoxDB, which local development uses instead. The image pull and boot then overlap install instead of adding about 30 seconds in front of the tests. The "Start test database" step waits for that start, then runs `pnpm local:up`, which in CI skips the database and Mailpit and applies the goose migrations and seeds (`queryctl migrate up` and `queryctl seed`, so the job needs Go).

The preview and all deploy jobs `need` `verify`, so nothing ships that failed lint, typecheck, tests, the build or the Go checks.

## Security

| Workflow | Trigger | What it does |
| --- | --- | --- |
| `codeql.yml` | Push/PR `main`/`dev`, Mondays 02:00 UTC | CodeQL `security-extended,security-and-quality`; PRs also run dependency review (`fail-on-severity: high`) |

Third-party actions (`pnpm/action-setup`, `FirebaseExtended/action-hosting-deploy`, `google-github-actions/auth`, `google-github-actions/setup-gcloud`) are pinned to a full commit SHA with the version in a trailing comment, because a tag can be moved to different code after review. Dependabot's GitHub Actions updates bump the SHA and the comment together.

## Mainweb deploy

Mainweb production is **Firebase App Hosting**, not `ci.yml`. App Hosting builds from `apphosting.yaml` when the connected branch updates, independent of whether `verify` passed — the gate is the `main` ruleset, so require the `Lint, typecheck, test, build` check there.

## Branch automation

| Workflow | Behavior |
| --- | --- |
| `dev-to-main-pr.yml` | Push to `dev` (or weekly schedule) → open or update PR into `main` |

## Uptime probe

| Workflow | Behavior |
| --- | --- |
| `uptime.yml` | Every 5 minutes (and manual): probes `/api/ping` from outside, then force-pushes a single orphan commit holding `uptime.json` to the `status-data` branch, which `/status` reads. One run at a time (`concurrency: uptime`). Scheduled runs can lag 5 to 15 minutes. See [Status page](../features/status.md#the-external-probe) |

## Housekeeping

| Workflow / config | Behavior |
| --- | --- |
| `dependabot.yml` | Weekly updates for npm (root), Go modules (`apps/api`, `apps/api/tools`), Docker (`apps/api`), and GitHub Actions |
| `prune-preview-channels.yml` | Deletes closed PRs' Firebase Hosting preview channels and Actions caches |

## Permissions

Deploy jobs need `contents: read` plus Hosting’s `pull-requests: write` / `checks: write` for preview comments. `deploy-backend` needs `id-token: write` for the OIDC exchange. The uptime probe needs `contents: write`. CodeQL needs `security-events: write`.
