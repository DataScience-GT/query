# Contributing

## Branching

- `main` is production. Pushes deploy from it.
- `dev` is integration. Pushes open or refresh an automated PR into `main`.
- Branch from `dev` unless you are fixing production.

`.github/CODEOWNERS` assigns `*` to `@aamoghS`.

Before changing code, read the [repo rules](./conventions.md#rules).

## Scripts

From the repo root:

```bash
pnpm lint       # warnings fail; fix them
pnpm typecheck
pnpm test
pnpm build
pnpm format
```

## Tests

Run `pnpm test` before opening a PR. The Go suites are in `apps/api`: run `go test ./...` with `TEST_DATABASE_URL` set to a disposable local server. See [Testing](./operations/testing.md).

## Never commit

Enable the hooks once per clone:

```bash
git config core.hooksPath .githooks
```

`.githooks/pre-commit` refuses:

- **Credentials:** `.env` and its variants, `*.pem`, `*.key`, `*.p12`, service-account JSON, ADC files, SSH keys. Secrets live in Secret Manager, and `apphosting.yaml` refers to them by name.
- **Keys pasted into ordinary files:** a private key block, or a `sk_live_` or `whsec_` value in a config or fixture. The Firebase web API key in `apphosting.yaml` is public and allowed.
- **`.claude/` and `.agents/`:** local agent tooling.

`.githooks/commit-msg` refuses attribution lines such as `Co-Authored-By: Claude`, `Claude-Session:` and `Generated with [Claude Code]`. They add a bot to the repo's contributor list.

Use `--no-verify` only for a false positive.

## Schema changes

The schema is the goose migrations in `apps/api/db/migrations`.

1. Add the next numbered file, `<number>_<what>.sql`, with `-- +goose Up` and `-- +goose Down` sections. Never edit a merged migration: production has already run it.
2. From `apps/api`, apply it: `DATABASE_URL=<a database you may change> go run ./cmd/queryctl migrate up`. `migrate status` lists what is pending. The Go tests build their databases from these files, so `go test ./...` runs your migration too.
3. Write or change the queries in `apps/api/db/queries/*.sql`, then regenerate `internal/dbq` with `CGO_ENABLED=0 go tool -modfile=tools/go.mod sqlc generate`. The `Go lint` job fails if generated code is stale.

`deploy-backend` runs `queryctl migrate up` while the old Go revision is still serving. So add first, remove later: add the column or table and ship its code in one release, and drop or rename the old one in a later release. A migration that removes something live code reads breaks production until the deploy finishes.

Indexes:

- Use `CREATE INDEX CONCURRENTLY IF NOT EXISTS` and `DROP INDEX CONCURRENTLY IF EXISTS`. They cannot run in a transaction, so start the file with `-- +goose NO TRANSACTION`.
- Name them `<table>_<columns>_idx` and say in a comment which query needs each.
- `queryctl` waits up to 3 seconds for a lock and allows 10 minutes per statement. A concurrent build waits on older transactions, so the 3-second limit can cancel it. That leaves an invalid index which a rerun skips. `00002_indexes.sql` shows how to raise the limit for one file and how to recover.

Unique indexes, cascades and current-hackathon lookup have caused bugs here. Read the comments on the table you touch.

## Issues

Report bugs with the [bug template](../.github/ISSUE_TEMPLATE/bug_report.md).
