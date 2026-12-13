# Testing

Root script:

```bash
pnpm test
```

That is `query-guard-local && vitest run`: every `*.test.ts` and `*.test.tsx` file in the repo (kept in a `__tests__/` folder beside the code they test), from the root `vitest.config.ts` (the archived `apps/hacklytics-2026` is skipped). It first runs `tooling/scripts/src/guard-local.ts`, which refuses a non-local `DATABASE_URL` or a Stripe live key. The TypeScript suites need no database, because mainweb never connects to one. The Go suites, below, do.

Files run in parallel in two groups, set up in the root `vitest.config.ts`. A file that calls `vi.mock`, `vi.doMock`, `vi.stubEnv` or `vi.stubGlobal`, or assigns to `process.env`, gets a fresh worker, because that state would leak into the next file. Every other file shares workers, so it does not reload the app. The grouping is read from the source, so a new test needs no config. Tests inside one file still run one at a time: they share their file's mocks.

CI: the `verify` job in `.github/workflows/ci.yml` on pushes to `main`/`dev` and on pull requests.

## Go service (`apps/api`)

```bash
cd apps/api
TEST_DATABASE_URL=postgresql://postgres:postgres@localhost:5434/neondb go test ./...
```

`TEST_DATABASE_URL` must point at a disposable local server (the compose one from `pnpm local:up` works). `internal/testdb` gives each test its own database, cloned from a template that the goose migrations built, so your new migration is exercised by every suite. The template is rebuilt when a migration file changes. A test that needs a database is skipped when the variable is unset or under `-short`, and `testdb` refuses to run against a host that is not local. CI runs `go test -race` in the three `Go test` shards, each against a Postgres without fsync; golangci-lint in `Go lint` does the vetting.

| Area | Where (indicative) |
| --- | --- |
| Each RPC service | `internal/rpc/<service>/*_test.go`. Most services pin their access levels in a golden file under `testdata/`, and fail with "access changed; rerun with -update" when a method's level moves |
| Every method refuses an anonymous caller | `cmd/server/rpc_test.go` (`TestEveryMethodRefusesAnonymous`) |
| Interceptors, access, errors | `internal/rpc/access_test.go`, `guards_test.go`, `errors_test.go` |
| Input scrub, security events | `internal/guard/*_test.go` |
| Rate limits, flood guard | `internal/ratelimit/ratelimit_test.go` |
| Check-in rules and rule-break flags | `internal/points/attendance_test.go`, `internal/checkin/*_test.go` |
| Membership grant, pricing, current edition | `internal/membership/*_test.go` |
| Judging, scheduling, scoring | `internal/judging/**/*_test.go` (golden files in `testdata/`) |
| HTTP routes: webhooks, cron, forms, resume, bootcamp files, metrics | `cmd/server/routes_*_test.go` |
| Migrations | `internal/migrate/migrate_test.go`, `internal/testdb/testdb_test.go` |

Some suites count database round trips (`testdb.CountQueries`) to pin a batched read. Those counts depend on timing, so they can flake on a busy machine: rerun one alone before assuming a regression.

## Mainweb

`apps/web/lib/__tests__/` and the `__tests__/` folders beside the route handlers under `app/` — phone formatting, hackathon slugs, `safe-callback`, pricing labels, the next-step and nav helpers, and the routes that only forward to Go (`bootcamp-routes.test.ts`, `discord-route.test.ts`, `nextauth-route.test.ts`: what the request carries and where it goes). The rules behind those routes (who may upload, the ZIP checks, the bucket) are Go's and are tested in `apps/api`. The root script globs all of them.

## Hacklytics

No automated tests. CI lints and builds the site in the `verify` job. `scripts/capture-vision.mts` lets people and agents drive the site in a browser; see [the site reference](../apps/hacklytics-2027.md#driving-the-site-from-an-agent). It is not a CI job.

## What “green” means

`pnpm test` does **not** run `pnpm lint`, `pnpm typecheck`, or `pnpm build`. CI runs all four in the `verify` job of `ci.yml`. Run all four before a release-quality PR:

```bash
pnpm lint && pnpm typecheck && pnpm test && pnpm build
```
