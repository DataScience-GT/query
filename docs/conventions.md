# Repo conventions

Rules for anyone changing the repo, coding agents included. Each section links to the detail.

## Branch flow

- `main` is production. Firebase App Hosting builds and deploys the web app from it. A push to `main` also deploys the Go backend and the Hacklytics site when their files changed.
- `dev` is integration. A push to `dev` opens or refreshes an automated PR into `main`.
- Branch from `dev` unless you are fixing production.
- App Hosting does not wait for CI. The `main` ruleset requires the `Lint, typecheck, test, build` check.

Detail: [Contributing](./contributing.md#branching), [CI/CD](./operations/ci-cd.md), [Deployment](./operations/deployment.md).

## Never commit

Run `git config core.hooksPath .githooks` once per clone. `pre-commit` refuses credentials (`.env` files, keys, service-account JSON), key material pasted into ordinary files, and anything under `.claude/` or `.agents/`. `commit-msg` refuses attribution lines such as `Co-Authored-By: Claude` or `Generated with [Claude Code]`. Details: [Contributing](./contributing.md#never-commit).

## Version

`apps/web/next.config.mjs` stamps each build `MAJOR.MINOR.PATCH`, shown at `/api/ping`.

- `MAJOR.MINOR` is the `version` field in `apps/web/package.json`. Every other `package.json` carries the same `MAJOR.MINOR.0`. Change them together with `pnpm version:set <version>` in a PR. A test fails if one differs.
- `PATCH` is the number of merges into `main` since that line last changed. Every 10 it rolls into `MINOR` (`x.y.9`, then `x.(y+1).0`).
- When a release is worth naming, add a row to the [version history](./tooling.md#version-history).

## Dependencies and pnpm

pnpm `12.30.1`, Node `>=24.11.0 <25` (`.nvmrc` is `24`). All pnpm settings live in `pnpm-workspace.yaml`. pnpm 12 reads none from `.npmrc` or `package.json`.

- Workspaces are `apps/*`, `packages/*` and `tooling/*`. Internal dependencies use `workspace:*`. `node tooling/scripts/src/restore-workspace.ts` repairs any that a tool flattened to `"*"`.
- A version that two or more workspaces use goes once in the `catalog:` block, and packages write `"catalog:"`.
- `overrides:` holds security pins. `allowBuilds:` allows or blocks each dependency build script. An install fails on an unreviewed one.
- CI installs with `--frozen-lockfile`, so commit `pnpm-lock.yaml` with any dependency change.

## Turbo tasks

From the root: `pnpm lint`, `pnpm typecheck`, `pnpm test`, `pnpm build`.

- Lint, typecheck and build go through `turbo run`. `pnpm test` runs the local-database guard, then `vitest run` with the root `vitest.config.ts`.
- `build`, `lint` and `typecheck` depend on `^build`, so a package builds after its dependencies.
- Filter to one workspace with `--filter`, for example `pnpm turbo run typecheck --filter=@query/auth`.
- CI runs these in separate jobs, and the `verify` job collects the results. `pnpm test` alone does not lint, typecheck or build.

## Tests and the database

Tests that need Postgres use a disposable local database, never production or Neon. `pnpm local:up` starts a PGBoxDB database and Mailpit, applies the goose migrations and seeds fake data. The TypeScript suites need no database. The Go suites in `apps/api` create their own databases from `TEST_DATABASE_URL`.

`tooling/scripts/src/guard-local.ts` runs before `pnpm test` and `pnpm local:up`. It refuses:

- a `DATABASE_URL` whose host is not `localhost`, `127.0.0.1`, `::1`, `db` or `postgres` (unset passes)
- an `EMAIL_SERVER_HOST` that is not local or `mailpit`

`ALLOW_NON_LOCAL_SERVICES=1` waives both `guard-local.ts` checks. An agent must not set it. `queryctl seed` runs its own database check (`apps/api/internal/seed/guard.go`), which nothing waives.

Detail: [Testing](./operations/testing.md), [Getting started](./getting-started.md#local-test-environment-one-command).

## Lint and format

- Lint is oxlint, set up per workspace in `oxlint.config.mts` from `@query/oxlint-config`. Warnings fail the run; fix them. Type-aware rules need `oxlint-tsgolint`.
- Typecheck is `tsrs --noEmit` (a Rust port of TypeScript 7, pinned exactly while in beta). The Hacklytics site uses `tsc --noEmit`.
- Format is Prettier with `@query/prettier-config`, which sorts imports and orders Tailwind classes. `pnpm format` writes; `prettier --check <files>` checks.

## Rules

- Every RPC method sets its `access` option in the proto (`ACCESS_ADMIN`, `ACCESS_SCANNER`, `ACCESS_PROJECT_LEADER`, `ACCESS_SUPER_ADMIN`, ...). Do not give a role-gated method `ACCESS_SIGNED_IN`.
- RPC input with dangerous HTML is rejected, not stripped. See [Security](./operations/security.md).
- Keep club and hackathon tables apart. Do not add `hackathon_id` to a club table.
- Put shared rules in a package every caller can import. Membership logic is in `apps/api/internal/membership`.
- `boundaries` in `turbo.json` enforces package layers. See [Architecture](./architecture.md#package-layers).

## Schema changes

Add a numbered goose migration in `apps/api/db/migrations`. Apply it from `apps/api` with `go run ./cmd/queryctl migrate up`, against a database you may change. Queries live in `apps/api/db/queries`, and sqlc generates `internal/dbq`. Never edit a merged migration. Read the comments on the table you touch. See [Contributing](./contributing.md#schema-changes).

## Where things live

| Looking for | Look in |
| --- | --- |
| Public site and portal pages, route handlers | `apps/web/app` (App Router; `(portal)` and `(auth)` are route groups) |
| RPC services, SQL, migrations, membership | `apps/api` (`internal/rpc/<service>`, `db/queries`, `db/migrations`, `internal/membership`) |
| Auth (NextAuth, email codes) | `packages/auth` |
| RPC contract (protos, generated clients) | `packages/contract` (`proto/query/v1`) |
| Org, site and time constants | `packages/core` |
| Design system | `packages/ui` |
| Hacklytics editions and the shared kit | `apps/hacklytics-2027`, `packages/event-kit` |
| Lint, format and TypeScript configs | `tooling/oxlint`, `tooling/prettier`, `tooling/typescript` |
| Repo scripts (local stack, guard, uptime probe) | `tooling/scripts/src` |
| Workflows | `.github/workflows` |
| Documentation | `docs/`, indexed in [Documentation](./README.md) |
