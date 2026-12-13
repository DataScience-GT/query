# Contributing

## Branching

Long-lived branches:

- `main` — production. App Hosting and Firebase Hosting deploys fire from here.
- `dev` — integration. Pushes open (or refresh) an automated PR into `main`.

Feature branches (anything other than `main`, `dev`, or `dependabot/**`) get an automated PR into `dev`. After `main` moves, `sync-main-to-branches.yml` merges `main` into `feature/*`, `fix/*`, `rework/*`, `refactor/*`, and `hackaton/*` when there is no conflict.

Name branches so [labeler](../.github/labeler.yml) can tag the PR: `feature/…`, `fix/…`, `docs/…`, `chore/…`.

Code owners: `.github/CODEOWNERS` assigns `*` to `@aamoghS`.

## Making changes

1. Branch from `dev` unless you are fixing production.
2. Keep club and hackathon concerns separate. Do not add `hackathon_id` to club tables.
3. Put shared rules in the package that every caller can import. Membership grant/link logic belongs in `apps/api/internal/membership`, not copied into the auth, Stripe and sign-in handlers.
4. Every RPC method sets its `access` option in the proto (`ACCESS_ADMIN`, `ACCESS_SCANNER`, `ACCESS_PROJECT_LEADER`, `ACCESS_SUPER_ADMIN`, ...), and the server refuses to start with a method that has none. Do not give a role-gated method `ACCESS_SIGNED_IN`.
5. Dangerous HTML in RPC input is **rejected**, not stripped. See [Security](./operations/security.md).
6. Prices live in `apps/api/internal/membership/pricing.go`. Do not hard-code dollar amounts in UI or Stripe calls.

## Scripts

From the repo root:

```bash
pnpm lint
pnpm typecheck
pnpm test
pnpm build
```

Lint is `--max-warnings 0`. Fix warnings rather than raising the cap.

Format:

```bash
pnpm format
```

## Tests

See [Testing](./operations/testing.md). At minimum, run `pnpm test` before opening a PR. The Go suites live next to the code in `apps/api` (`go test ./...`, with `TEST_DATABASE_URL` set to a disposable local server).

Hacklytics end-to-end:

```bash
pnpm --filter hacklytics2027 e2e
```

## Coding agents

[Conventions](./conventions.md) is the short version of these rules for a coding agent. The repo ships an MCP server for them, registered in `.mcp.json`, that lists workspaces, routes and code symbols from the source and runs `lint`, `typecheck`, `test` and `build`. See [Tooling](./tooling.md#repo-mcp-server).

## Never commit

Enable the hooks once per clone:

```bash
git config core.hooksPath .githooks
```

`.githooks/pre-commit` refuses staged credentials, `.githooks/commit-msg`
refuses generated attribution lines, and `.gitignore` keeps both out of
`git add .` in the first place. What they cover:

- **Credentials** — `.env` and every variant, `*.pem`, `*.key`, `*.p12`,
  service-account JSON, ADC files, SSH keys. Secrets live in Secret Manager and
  are referenced from `apphosting.yaml` by name.
- **Key material pasted into ordinary files** — a private key block or a
  `sk_live_` / `whsec_` value in a config or fixture leaks exactly as much as
  the key file would. The Firebase *web* API key in `apphosting.yaml` is public
  and is not this.
- **`.claude/` and `.agents/`** — local agent tooling, shared with nobody. This
  repo's history was rewritten once to remove `.claude/`.
- **Attribution lines in commit messages** — no `Co-Authored-By: Claude`, no
  `Claude-Session:`, no `Generated with [Claude Code]`. They put a bot in this
  repo's GitHub contributor list.

`--no-verify` is there for a false positive, not for getting past a real one.

## Schema changes

The schema belongs to goose migrations in `apps/api/db/migrations`. The Drizzle schema that used to be in `packages/db` is gone, and no deploy runs `drizzle-kit push`.

1. Add the next numbered file to `apps/api/db/migrations/` (`00004_<what>.sql`; `00003_payment_grant.sql` is the latest) with `-- +goose Up` and `-- +goose Down` sections. Never edit one that has merged: production has already run it.
2. From `apps/api`, apply it with `DATABASE_URL=<a database you are allowed to change> go run ./cmd/queryctl migrate up`. `migrate status` lists what is pending. The Go tests build each test database from these files (set `TEST_DATABASE_URL` to a disposable local server), so `go test ./...` runs your migration too.
3. Write or change the queries that use it in `apps/api/db/queries/*.sql`, then regenerate `internal/dbq` with `CGO_ENABLED=0 go tool -modfile=tools/go.mod sqlc generate`. sqlc reads the migrations as its schema, and the `Go lint` job fails if the generated code is stale.

`deploy-backend` runs `queryctl migrate up` before the new Go revision starts, while the old one is still serving. So expand, then contract: add the column or table and ship the code that uses it in one release, and drop or rename the old one in a later release. A migration that removes something live code still reads breaks production until the deploy finishes.

Indexes use `CREATE INDEX CONCURRENTLY IF NOT EXISTS` and `DROP INDEX CONCURRENTLY IF EXISTS`, which cannot run inside a transaction, so the file starts with `-- +goose NO TRANSACTION`. Name them `<table>_<columns>_idx` and say in a comment which query needs each. `queryctl` gives a lock wait up to 3 seconds and a statement 10 minutes (`internal/migrate/migrate.go`). A concurrent build waits on older transactions and a 3-second limit cancels it, leaving an invalid index that a rerun skips: `00002_indexes.sql` shows how to raise the limit for one file and how to recover.

Unique indexes, cascade behavior, and “current hackathon” resolution have bitten this product before. Read the comments on the table you are touching.

## Workspace protocol

Internal packages use `workspace:*`. `node tooling/scripts/src/restore-workspace.ts` rewrites accidental `"*"` versions back to `workspace:*` if a tool flattened them.

## Issues

Use [`.github/ISSUE_TEMPLATE/bug_report.md`](../.github/ISSUE_TEMPLATE/bug_report.md) for bugs.
