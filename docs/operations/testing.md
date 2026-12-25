# Testing

## TypeScript

```bash
pnpm test
```

This runs `query-guard-local && vitest run` over every `*.test.ts` and `*.test.tsx` file, using the root `vitest.config.ts`. Tests sit in a `__tests__/` folder beside the code. The guard refuses a non-local `DATABASE_URL`. These suites need no database.

Files run in parallel. A file that calls `vi.mock`, `vi.doMock`, `vi.stubEnv` or `vi.stubGlobal`, or assigns to `process.env`, gets a fresh worker so its state cannot leak. Other files share workers. The config reads this from the source, so a new test needs no setup. Tests inside one file run one at a time.

What is covered:

- `apps/web`: components, pages, `lib/` helpers, and the route handlers that only forward to Go (what the request carries and where it goes). The rules behind those routes are tested in `apps/api`.
- `packages/auth`, `packages/ui`, `packages/event-kit`, `apps/hacklytics-2027`, `tooling/scripts` and the generator under `turbo/generators`.

## Go service (`apps/api`)

```bash
cd apps/api
TEST_DATABASE_URL=$(pgboxdb url query_local) go test ./...
```

`TEST_DATABASE_URL` must point at a disposable local server; the one from `pnpm local:up` works. `testdb` refuses a host that is not local. Each test gets its own database, cloned from a template built from the migrations, so every suite runs your new migration. The template is rebuilt when a migration file changes. Database tests are skipped when the variable is unset or with `-short`.

| Area | Where |
| --- | --- |
| Each RPC service | `internal/rpc/<service>/*_test.go`. Most pin access levels in a golden file under `testdata/`; if a level changes on purpose, rerun with `-update` |
| Anonymous callers refused by every method | `cmd/server/rpc_test.go` (`TestEveryMethodRefusesAnonymous`) |
| Interceptors, access, errors | `internal/rpc/access_test.go`, `guards_test.go`, `errors_test.go` |
| Input scrub, security events | `internal/guard/*_test.go` |
| Rate limits, flood guard | `internal/ratelimit/ratelimit_test.go` |
| Check-in rules and flags | `internal/points/attendance_test.go`, `internal/checkin/*_test.go` |
| Membership rules, current edition | `internal/membership/*_test.go` |
| Judging, scheduling, scoring | `internal/judging/**/*_test.go` |
| HTTP routes (cron, forms, resume, bootcamp files, metrics) | `cmd/server/routes_*_test.go` |
| Migrations | `internal/migrate/migrate_test.go`, `internal/testdb/testdb_test.go` |

Suites that count database round trips (`testdb.CountQueries`) depend on timing and can flake on a busy machine. Rerun one alone before calling it a regression.

## Hacklytics site

Unit tests run with `pnpm test`. CI lints and builds the site. `scripts/capture-vision.mts` drives it in a browser for people and agents ([site reference](../apps/hacklytics-2027.md#driving-the-site-from-an-agent)); CI does not run it.

## Before a PR

`pnpm test` does not lint, typecheck or build. CI runs all of them in separate jobs ([CI/CD](./ci-cd.md)). To check locally:

```bash
pnpm lint && pnpm typecheck && pnpm test && pnpm build
```
