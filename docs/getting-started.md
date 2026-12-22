# Getting started

This guide gets a local copy of **query** running: Postgres, schema, env, and both Next.js sites.

## Prerequisites

- **Node.js** `>=24.11.0 <25` (`.nvmrc` pins `24`; CI uses it too)
- **pnpm** `12.18.0` (see `packageManager` in the root `package.json`)
- **Docker** (for local Postgres)
- **Go** (the version in `apps/api/go.mod`): the backend, the migrations and the seed run with it
- Optional: **gcloud** and **Firebase CLI** if you need production secrets or deploys

Enable Corepack so the repo’s pnpm version is used:

```bash
corepack enable
corepack prepare pnpm@12.18.0 --activate
```

## Install

```bash
pnpm install
```

Workspaces are defined in `pnpm-workspace.yaml`: `apps/*`, `packages/*`, and `tooling/*`. Dependency versions shared by two or more workspaces live once in the `catalog:` block of that file; packages reference them as `"catalog:"`.

## Local test environment (one command)

Install [PGBoxDB](https://pgboxdb.com) once. It is a disposable Postgres runtime for Linux and macOS (on Windows, run the two install commands below inside WSL, in your default distro; `local:up` then calls it through `wsl -e`), and it replaces a Postgres container.

```bash
npm i -g pgboxdb     # one time
pgboxdb init         # one time; add --port N if 5432 is taken
pnpm local:up
pnpm dev
```

`local:up` copies `.env.example` to `.env` and `apps/web/.env.local` (never overwriting), starts the PGBoxDB runtime, creates a permanent `query_local` database if it is missing, writes its URL into both env files as `DATABASE_URL`, starts [Mailpit](https://mailpit.axllent.org) from `docker/compose.local.yml`, then applies the goose migrations and seeds fake data (`queryctl migrate up` and `queryctl seed`, which need Go). Nothing in it reaches an outside service. Mailpit is the only part that needs Docker: sign-in codes are emailed, so the app needs an SMTP inbox to log in against. `pnpm local:down` stops Mailpit and keeps the database; `pnpm local:reset` also drops `query_local`.

**Signing in.** Google and Discord need real OAuth apps, so use the email code instead. Enter `admin@example.test` (super admin) on `/login`, open Mailpit at [http://localhost:8025](http://localhost:8025) and type the 6-digit code from the message. Any address works; it is delivered to Mailpit and nowhere else. Other seeded accounts, all at `example.test`: `member-new`, `member-cont`, `member-lapsed`, `visitor-1`, `visitor-2`, `hacker-1` to `hacker-8` and `judge`.

**What the seed holds.** An admin, three members (one with the current bootcamp, one lapsed) and non-members; club events and four bootcamp sessions for the current term with workshops and check-ins; an in-progress hackathon edition with eight registrations in every status, two teams and submitted projects; an open judging setup (challenges, rooms, rubric, judges, entries); 144 `status_sample` rows for `/status`; and the club project roster. `go run ./cmd/queryctl seed` (from `apps/api`; `--scale N` adds more people) is safe to re-run.

**Payments.** `STRIPE_MOCK_MODE=true` (the default in `.env.example`) records a paid membership with no network call. To try real Checkout, switch it off and set **test-mode** keys (`sk_test_`, `pk_test_`); see [Stripe test cards](https://docs.stripe.com/testing), e.g. `4242 4242 4242 4242`.

**Guardrails.** `tooling/scripts/src/guard-local.ts` runs before `pnpm test`, `pnpm local:up` and the mainweb `dev` script (which checks only Stripe keys and the SMTP host). `queryctl seed` applies the same local-database check itself (`apps/api/internal/seed/guard.go`), and `local:up` also checks it first. It refuses a `DATABASE_URL` that is not `localhost`, `127.0.0.1`, `::1`, `db` or `postgres`, and an SMTP host that is not local, unless `ALLOW_NON_LOCAL_SERVICES=1` is set. It refuses Stripe live keys (`sk_live_`, `rk_live_`, `pk_live_`) whenever `NODE_ENV` is not `production`, with no override. An unset `DATABASE_URL` passes, which is how CI runs. Deploys run `queryctl migrate up` directly and are unaffected. The resume and bootcamp buckets are unset locally, so uploads return 503 rather than touching Cloud Storage.

## Local database

Production uses Neon (serverless Postgres). `pnpm local:up` does this for you; to do it by hand, make a PGBoxDB database and point `DATABASE_URL` at it. Add `--ttl 3h` to `create` for a database that expires on its own.

```bash
pgboxdb start
pgboxdb create query_local
cd apps/api
DATABASE_URL=$(pgboxdb url query_local) go run ./cmd/queryctl migrate up
```

The schema is the goose migrations in `apps/api/db/migrations`; `migrate status` lists them and `migrate up` applies what is pending. To change it, see [Contributing](./contributing.md#schema-changes).

## Environment

Copy the names from [Environment variables](./operations/environment.md) into a root `.env` (and `apps/web/.env.local` if you prefer Next’s local loader). The minimum to boot the portal against local Postgres (`DATABASE_URL` is read by the Go service; mainweb never connects to the database):

```
DATABASE_URL=<output of `pgboxdb url query_local`>
BACKEND_URL=http://localhost:8080
AUTH_SECRET=<random 32+ byte string>
NEXTAUTH_SECRET=<same as AUTH_SECRET>
AUTH_URL=http://localhost:3001
NEXTAUTH_URL=http://localhost:3001
```

Google / Discord OAuth, SMTP, and Stripe are optional for browsing public pages. Login, membership checkout, and email codes need the corresponding secrets.

If you have GCP access to project `dsgt-website`, you can pull secrets instead of typing them. See [GCP setup](./operations/gcp-setup.md) and [Deployment](./operations/deployment.md).

## Run

From the repo root:

```bash
pnpm dev
```

Turbo runs every workspace `dev` task, including the Go service (`apps/api`, `go run ./cmd/server`). The sites and the service:

| Site | URL | Notes |
| --- | --- | --- |
| Main website + portal | [http://localhost:3001](http://localhost:3001) | Next.js App Router, `output: "standalone"` |
| Go backend | [http://localhost:8080](http://localhost:8080) | Connect RPC and the file routes; reads `DATABASE_URL`, `PORT` defaults to 8080. mainweb reaches it through `BACKEND_URL` |
| Hacklytics 2027 | [http://localhost:3000](http://localhost:3000) | Astro static marketing site (`astro dev`, port set in `astro.config.mjs`) |

Useful filters:

```bash
pnpm --filter web dev                 # main site only
pnpm --filter hacklytics2027 dev      # event site only
(cd apps/api && go run ./cmd/server)  # Go service only
```

## Common scripts

| Command | What it does |
| --- | --- |
| `pnpm dev` | All workspace `dev` tasks |
| `pnpm build` | `turbo run build` |
| `pnpm lint` | oxlint across workspaces, warnings fail |
| `pnpm typecheck` | `tsrs --noEmit` via Turbo |
| `pnpm test` | Vitest across the TypeScript workspaces (the root `vitest.config.ts`) |
| `go test ./...` | The Go suites, from `apps/api`; they need `TEST_DATABASE_URL` (see [Testing](./operations/testing.md)) |
| `pnpm format` | Prettier write |

Database commands are `queryctl` subcommands, run from `apps/api`:

```bash
go run ./cmd/queryctl migrate up
go run ./cmd/queryctl migrate status
go run ./cmd/queryctl seed
go run ./cmd/queryctl cleanup   # counts what the daily cleanup would remove
```

## First-admin bootstrap

Staff roles live in the `admin` table. After signing in once (so a `user` row exists), grant yourself `super_admin` in the database, then use `/admin/staff` to appoint others. There is no public self-serve admin signup.

## Troubleshooting

**`DATABASE_URL not set - database operations will fail`**  
The Go service logs this and starts anyway, so its health check can answer; its database check fails and the calls that need the database are refused with "Service unavailable. Try again later." Set `DATABASE_URL` and restart.

**OAuth “State cookie was missing”**  
`AUTH_URL` / `NEXTAUTH_URL` must match the origin you actually open (including port). PKCE + state checks are required; do not disable them.

**Port already in use**  
Mainweb is `--port 3001`. Hacklytics uses Next’s default 3000.
