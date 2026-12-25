# CI/CD

Workflows live in `.github/workflows/`.

## Pipeline

`ci.yml` runs on every PR and every push to `main` and `dev`.

The `changes` job picks what runs:

- A PR runs only the areas it touches.
- A push to `main` that merges a `dev` commit with the same tree, already passed on `dev`, runs lint, typecheck and build, and skips the tests.
- A push to `dev`, any other push to `main`, or a change to `ci.yml` runs everything.

| Job | What it does |
| --- | --- |
| `check` | `turbo boundaries`, then `turbo run lint typecheck` |
| `test` (2 shards) | `pnpm test --shard`, each with its own database |
| `go` (4 shards) | `go test -race` in `apps/api`, each with its own `postgres:18.6` service, fsync off |
| `go-lint` | `golangci-lint`, `govulncheck`, and `sqlc generate` must leave `internal/dbq` unchanged |
| `contract` | Regenerating `packages/contract` must leave the tree clean |
| `docker` | Builds the `apps/api` image, starts it and waits for `/healthz` |
| `build` | `turbo run build`; uploads `apps/hacklytics-2027/out` as `hacklytics-out` |
| `verify` | Named `Lint, typecheck, test, build`. Fails unless every job above passed or was skipped by `changes`. The `main` ruleset requires it, so keep the name. |

These jobs need `verify`:

| Job | When | What it does |
| --- | --- | --- |
| `preview-hacklytics` | PRs from this repo (not forks or Dependabot) that change web code | Deploys to Firebase Hosting channel `pr-N` |
| `deploy-hacklytics` | Push to `main` that changed Hacklytics files | Deploys to the live `hacklytics` target |
| `deploy-backend` | Push to `main` that changed `apps/api` or `ci.yml` | Deploys the Go service to Cloud Run |
| `release` | Push to `main` | GitHub Release and packages ([Tooling](../tooling.md#releases)) |

"Changed" means since the previous `main` run. Both deploys also run when that run did not pass, and on a re-run.

### Backend deploy

Project `dsgt-website`, region `us-east4`. In order:

1. Authenticate with Workload Identity Federation, using the repository variables `GCP_WORKLOAD_IDENTITY_PROVIDER` and `GCP_DEPLOY_SERVICE_ACCOUNT`. There is no key, and the provider accepts only `main`.
2. Build `apps/api` and push it to Artifact Registry as `query/backend:<sha>`.
3. Deploy and run the Cloud Run job `query-migrate` (`queryctl migrate up`, no retries). A failed migration stops the deploy before the service changes.
4. `gcloud run deploy query-backend`, private. The step sets the service's whole env and secret list: a variable removed from it is removed from the service.
5. Publish the image to `ghcr.io/datascience-gt/query-backend` (tags `<sha>` and `latest`).

A second deploy waits for the first instead of cancelling it, so an older image never ends up on a newer schema. Setup and sizing: [Deployment](./deployment.md#go-backend--cloud-run).

### Test database

Each `test` job starts Postgres from `docker/compose.ci.yml` in the background, then runs `pnpm local:up`. In CI that skips PGBoxDB and Mailpit and only applies migrations and seeds.

### Caches

| Job | Path | Key |
| --- | --- | --- |
| `check` | `.turbo/cache` | `turbo-lint-<os>-<sha>`. Entries older than a week are dropped |
| `build` | `apps/web/public/photos` | Hash of the source photos, `image-sizes.mjs`, `build-photos.ts` and `pnpm-lock.yaml`. No `restore-keys`: restored files are treated as fresh, which is only right for identical sources |
| `build` | `apps/web/.next/cache` | `next-<os>-<lockfile hash>-<sha>` |

- `build` runs turbo with `--no-cache`. Storing the web build grew `.turbo/cache` to several GB.
- All caches share 10 GB. Past that GitHub evicts the least recently used and jobs start cold. Large Go caches are saved only on pushes to `dev` and `main`, `prune-caches` keeps only the newest of each per-commit cache, and `prune-preview-channels.yml` deletes closed PRs' caches.
- If a cached build looks wrong, change the key prefix in `ci.yml` (for example `next-` to `next-v2-`).

## Web app deploy

Firebase App Hosting deploys the web app, not `ci.yml`. It builds from `apphosting.yaml` when `main` updates, whether or not `verify` passed. The `main` ruleset that requires `Lint, typecheck, test, build` is the only gate.

## Other workflows

| Workflow | Trigger | What it does |
| --- | --- | --- |
| `codeql.yml` | Push and PR to `main`/`dev`, Mondays 02:00 UTC | CodeQL (`security-extended,security-and-quality`) on code and workflows. PRs also get dependency review, failing on high |
| `dev-to-main-pr.yml` | Push to `dev`, Mondays 13:00 UTC, manual | Opens the `dev` to `main` PR if none is open. With the `SYNC_PR_TOKEN` secret it opens as the maintainer, so Greptile and CodeRabbit review it and CI starts without approval |
| `uptime.yml` | Every 5 minutes, manual | Probes `/api/ping` and force-pushes `uptime.json` as a single commit to the `status-data` branch, which `/status` reads. Scheduled runs can lag 5 to 15 minutes. See [Status page](../features/status.md#the-external-probe) |
| `prune-preview-channels.yml` | PR closed, Mondays 06:30 UTC, manual | Deletes closed PRs' preview channels and caches |
| `dependabot.yml` (config) | Weekly | Opens update PRs into `dev` for npm, Go modules (`apps/api`, `apps/api/tools`), Docker (`apps/api`) and GitHub Actions |

## Security rules for workflows

- Pin every action to a full commit SHA with the version in a trailing comment; a tag can be moved after review. Dependabot updates both.
- Give each job only what it needs: `deploy-backend` uses `id-token: write` and `packages: write`, `release` uses `contents: write` and `packages: write`, Hosting deploys use `checks: write` (previews also `pull-requests: write`), the uptime probe `contents: write`, CodeQL `security-events: write`.
