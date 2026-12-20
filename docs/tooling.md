# Tooling

Shared configs under `tooling/`. Each is a workspace package consumed via `workspace:*`.

| Path                 | Package                  | Exports                                                                                                                                   |
| -------------------- | ------------------------ | ----------------------------------------------------------------------------------------------------------------------------------------- |
| `tooling/oxlint`     | `@query/oxlint-config`   | `./base.json`, `./react.json`, `./next.json`, `./react-internal.json`, imported by package name from each workspace's `oxlint.config.mts` |
| `tooling/prettier`   | `@query/prettier-config` | `.` (`index.js`) — import sort + Tailwind plugin                                                                                          |
| `tooling/typescript` | `@query/tsconfig`        | `./base.json`                                                                                                                             |

Each linted package has an `oxlint.config.mts`, and warnings fail the run. `base.json` also turns on type-aware rules, which need `oxlint-tsgolint`. `pnpm typecheck` runs `tsrs`, a Rust port of TypeScript 7, pinned exactly while it is in beta. `typescript` stays in place for `next build`.

## Turbo

Root `turbo.json` defines `build`, `dev`, `lint`, `typecheck`, `test`, `format`, and `clean`. `globalPassThroughEnv` hands secrets and tunables (database, auth, Stripe, email, DDoS, proxy hops) to every task without hashing them, so changing one does not bust the cache. `test` hashes `DATABASE_URL` on its own.

`apps/web/turbo.json` extends the root and sets Next `.next/**` build outputs.

`turbo/generators/` holds two Plop generators. `init` scaffolds a new `packages/<name>` with oxlint, package.json, tsconfig, and `src/index.ts`. Run it with `pnpm turbo gen init`. `hacklytics` scaffolds a Hacklytics edition site on the event kit and wires its deploy. Run it with `pnpm turbo gen hacklytics`, see [Starting a new edition](./apps/new-edition.md).

`tooling/scripts/src/restore-workspace.ts` rewrites internal deps a tool flattened to `"*"` back to `workspace:*`. Run it from the repo root with `node tooling/scripts/src/restore-workspace.ts`.

## Build version

`apps/web/next.config.mjs` stamps every build with `NEXT_PUBLIC_APP_VERSION` as `MAJOR.MINOR.PATCH`, and with the short SHA as `NEXT_PUBLIC_APP_COMMIT`. `/api/ping` returns both, so `curl https://datasciencegt.org/api/ping` shows what is live.

- `MAJOR.MINOR` come from `version` in `apps/web/package.json`, set with `pnpm version:set` (below).
- `PATCH` is the number of merges into `main` since that `version` line last changed, so each deploy adds one. Every 10 it rolls into `MINOR` (`3.4.9` is followed by `3.5.0`), so the patch is always one digit.
- App Hosting clones with depth 1, which has no history to count. The config detects a shallow clone and runs `git fetch --unshallow` against the public repo first, which adds about 15 seconds to the build.
- A build with no git at all reports the `package.json` version as is.
- A turbo cache hit replays the version of the build it cached, which is the same code.

To ship a release worth naming, run `pnpm version:set 4.2.0` in a PR. The patch restarts from that commit.

### Which versions mean something

There is one version for everything. Every `package.json` in the repo (the root, `packages/*`, `tooling/*` and `apps/*`) carries the same `version` as `apps/web`, written `MAJOR.MINOR.0`. Only the site's `PATCH` is different: it is computed at build time, as above, and never written to a file.

- Change it in all files at once with `pnpm version:set 3.7.0`. It rewrites only the `version` field of each `package.json`, so nothing else in the files moves.
- `tooling/scripts/src/__tests__/versions.test.ts` fails `pnpm test` and names each package whose `version` differs from `apps/web`, so they cannot drift. A new package starts at the current version.
- `next.config.mjs` counts merges since the last change to `apps/web/package.json` only, so the other files change in the same commit without affecting the count.

Dependency versions follow the same idea. A dependency that two or more workspaces use, or that has to move in lockstep (`turbo` and `eslint-plugin-turbo`), is pinned once in the `catalog` in `pnpm-workspace.yaml` and referenced as `"catalog:"`. Catalog entries are exact versions.

### Releases

Every push to `main` that passes `verify` makes a GitHub Release, tagged `v<version>` with the build version above. The `release` job in `ci.yml` computes it with `node tooling/scripts/src/app-version.mjs`, the same script `next.config.mjs` runs, so the tag and `/api/ping` agree. A rerun finds the tag and does nothing.

Each release holds:

- The website version and commit. App Hosting deploys the site by itself, so the release marks the version of `main` it builds.
- The backend image as `ghcr.io/datascience-gt/query-backend@sha256:...`, tagged `v<version>` when the backend deployed in that run. Otherwise the digest is the image already live, under the tag of the release that built it.
- `@query/core` and `@query/event-kit` on GitHub Packages at the same version, published as `@datascience-gt/core` and `@datascience-gt/event-kit` (GitHub takes npm packages only under the owner's scope). The names and versions are set in the CI checkout only; the files in git keep `@query/*` at `MAJOR.MINOR.0`.

To reproduce a version, run `git checkout v<version> && pnpm install --frozen-lockfile`, then build the site or `docker build apps/api`, or pull the image by its digest.

### Version history

The versions before 3.4 were assigned after the fact, from the repo history.

| Version | Since   | What changed                                                                                                                                                                  |
| ------- | ------- | ----------------------------------------------------------------------------------------------------------------------------------------------------------------------------- |
| 1.x     | 2025-06 | Single Next.js club site                                                                                                                                                      |
| 2.x     | 2025-12 | pnpm and turbo monorepo with `db`, `auth`, `api`; live on App Hosting with Stripe in 2026-01                                                                                  |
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

| File                    | Role                                                                                                                                                                                                                                                                                                                                 |
| ----------------------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `.nvmrc`                | Node 24                                                                                                                                                                                                                                                                                                                              |
| `pnpm-workspace.yaml`   | Workspace globs, the `catalog` of shared dependency versions (packages use `"catalog:"`), plus every pnpm setting: `overrides` (security pins), `allowBuilds`, `autoInstallPeers`, `publicHoistPattern` (hoists prettier), `frozenLockfile`. pnpm 12 reads settings only from here — not `.npmrc`, not `package.json`'s `pnpm` field |
| `.vscode/settings.json` | Quiet terminal bell; disable compile-hero on save                                                                                                                                                                                                                                                                                    |
