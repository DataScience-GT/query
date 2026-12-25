# Tooling

Shared configs and scripts under `tooling/`, each a workspace package used with `workspace:*`.

| Path | Package | Contents |
| --- | --- | --- |
| `tooling/oxlint` | `@query/oxlint-config` | `base.json`, `react.json`, `next.json`, `react-internal.json`, imported by each workspace's `oxlint.config.mts` |
| `tooling/prettier` | `@query/prettier-config` | `index.js`: import sorting and the Tailwind plugin |
| `tooling/typescript` | `@query/tsconfig` | `base.json` |
| `tooling/scripts` | `@query/scripts` | Local stack, local-database guard, version and uptime scripts |

Lint warnings fail the run. `base.json` also turns on type-aware rules, which need `oxlint-tsgolint`. `pnpm typecheck` runs `tsrs` (a Rust port of TypeScript 7, pinned exactly while in beta), except the Hacklytics site, which runs `tsc`. `typescript` stays installed for `next build`.

## Turbo

The root `turbo.json` defines `build`, `start`, `dev`, `lint`, `typecheck`, `test`, `format` and `clean`.

- `globalPassThroughEnv` makes secrets and tunables visible to every task without hashing them.
- `test` also hashes `DATABASE_URL`.
- `apps/web/turbo.json` sets the Next.js build outputs and hashes the variables that build reads.

`turbo/generators/` holds two generators:

- `pnpm turbo gen init` creates `packages/<name>` with an oxlint config, `package.json`, `tsconfig.json` and `src/index.ts`. It does not create `turbo.json`, so add one with a [layer tag](./architecture.md#package-layers).
- `pnpm turbo gen hacklytics` creates a Hacklytics edition site and wires its deploy. See [Starting a new edition](./apps/new-edition.md).

If a tool rewrites internal dependencies to `"*"`, run `node tooling/scripts/src/restore-workspace.ts` from the repo root to restore `workspace:*`.

## Build version

`apps/web/next.config.mjs` stamps every build with `NEXT_PUBLIC_APP_VERSION` (`MAJOR.MINOR.PATCH`) and `NEXT_PUBLIC_APP_COMMIT` (short SHA). `curl https://datasciencegt.org/api/ping` shows what is live.

- `MAJOR.MINOR` comes from `version` in `apps/web/package.json`.
- `PATCH` is the number of merges into `main` since that line last changed, so each deploy adds one. Every 10 it rolls into `MINOR` (`x.y.9`, then `x.(y+1).0`).
- App Hosting clones with depth 1, so the build first runs `git fetch --unshallow` against the public repo. If that fails, the build still passes and shows the bare `package.json` version. Look for `[version] could not count merges` in the build log.

### One version everywhere

Every `package.json` (root, `packages/*`, `tooling/*`, `apps/*`) carries the same `version` as `apps/web`, written `MAJOR.MINOR.0`. The site's `PATCH` is computed at build time and never written to a file.

- To change the version, run `pnpm version:set MAJOR.MINOR.0` in a PR. It edits only the `version` field of each `package.json`. The patch count restarts from that commit.
- `tooling/scripts/src/__tests__/versions.test.ts` fails `pnpm test` and names each package that differs.

A dependency that two or more workspaces use, or that must move in lockstep (`turbo` and `eslint-plugin-turbo`), is pinned once in the `catalog` in `pnpm-workspace.yaml` and referenced as `"catalog:"`. Catalog entries are exact versions.

### Releases

A push to `main` that passes `verify`, with no failed deploy, makes a GitHub Release tagged `v<version>`. The `release` job in `ci.yml` computes the version with `apps/web/app-version.mjs`, the same script the site build runs. A rerun finds the tag and does nothing.

Each release holds:

- The website version and commit. App Hosting deploys the site on its own.
- The backend image, `ghcr.io/datascience-gt/query-backend@sha256:...`. It is tagged `v<version>` when the backend deployed in that run. Otherwise it is the image already live.
- `@query/core` and `@query/event-kit` on GitHub Packages, published as `@datascience-gt/core` and `@datascience-gt/event-kit` at the same version. Installing them needs a token with `read:packages`; the release notes show the `.npmrc` lines.

To reproduce a version, run `git checkout v<version> && pnpm install --frozen-lockfile`, then build the site or `docker build apps/api`, or pull the image by digest.

### Version history

| Version | Since   | What changed                                                                                                                                                                  |
| ------- | ------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1.x     | 2025-06 | Single Next.js club site                                                                                                                                                      |
| 2.x     | 2025-12 | pnpm and turbo monorepo with `db`, `auth`, `api`; live on App Hosting in 2026-01                                                                                              |
| 3.0     | 2026-02 | Member portal: login, dashboards, admin, judge                                                                                                                                |
| 3.1     | 2026-03 | Hacklytics 2027 event site                                                                                                                                                    |
| 3.2     | 2026-05 | Public status page                                                                                                                                                            |
| 3.3     | 2026-08 | Docs and the vitest suite                                                                                                                                                     |
| 3.4     | 2026-10 | Judging scheduler (CP-SAT)                                                                                                                                                    |
| 3.5     | 2026-11 | Monorepo restructure: enforced package layers, `@query/core`, the `@query/event-kit` Hacklytics kit and `pnpm turbo gen hacklytics`                                           |
| 3.6     | 2026-11 | Lighter portal: judging console and desk load on demand, sign-in and error pages skip the portal data stack, the sidebar nav is drawn on the server                           |
| 4.0     | 2026-11 | One design across the public site and portal (dark teal, DS@GT logo), shared confirm dialog and error screens, per-page tab titles                                            |
| 4.1     | 2026-11 | Security fixes, judge application review screen with an in-person question, optional shared Redis (Upstash) for cache invalidation and rate limits, off until Hacklytics 2027 |
| 4.2     | 2026-11 | Drizzle ORM and Kit 1.0 (rc.6) with the drizzle-kit MCP server for agents, ui-sdk, event photos across the public site at higher quality, a fuller History page               |
| 4.4     | 2026-11 | Hacklytics: Digital Bloom: Discord linking with flower and Ramadan roles (no bot), flowers assigned on acceptance, the Digital Bloom hacker portal, flower check-in passes    |

## Other root files

- `.nvmrc`: Node 24.
- `pnpm-workspace.yaml`: workspace globs, the `catalog`, and pnpm settings (`overrides` for security pins, `allowBuilds`, `autoInstallPeers`, `publicHoistPattern`). pnpm 12 reads settings only from this file, not from `.npmrc` or `package.json`.
