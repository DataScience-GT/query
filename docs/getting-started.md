# Getting started

Run **query** locally: Postgres, schema, seed data, both sites and the Go service.

## Prerequisites

- **Node.js** `>=24.11.0 <25` (`.nvmrc` pins `24`)
- **pnpm** `12.30.1`
- **Go**, the version in `apps/api/go.mod`. The backend, migrations and seed use it.
- **PGBoxDB** for Postgres (below)
- **Docker**, only for the local mail inbox (Mailpit)
- Optional: **gcloud** and **Firebase CLI**, for production secrets or deploys

Enable Corepack so the repo's pnpm version is used:

```bash
corepack enable
corepack prepare pnpm@12.30.1 --activate
```

## Install

```bash
pnpm install
```

## Local test environment (one command)

Install [PGBoxDB](https://pgboxdb.com) once. It runs a disposable Postgres on Linux and macOS. On Windows, run the two install commands below inside your default WSL distro; `local:up` then calls it through `wsl -e`.

```bash
npm i -g pgboxdb     # one time
pgboxdb init         # one time; add --port N if 5432 is taken
pnpm local:up
pnpm dev
```

`pnpm local:up`:

1. Copies `.env.example` to `.env` and `apps/web/.env.local`. It never overwrites them.
2. Starts PGBoxDB, creates the `query_local` database if it is missing, and writes its URL into both files as `DATABASE_URL`.
3. Starts [Mailpit](https://mailpit.axllent.org) from `docker/compose.local.yml`. Without Docker this step only warns, and sign-in codes are not delivered.
4. Applies the migrations and seeds fake data (`queryctl migrate up` and `queryctl seed`).

Nothing in it reaches an outside service. `pnpm local:down` stops Mailpit and keeps the database. `pnpm local:reset` also drops `query_local`.

### Sign in

Google and Discord need real OAuth apps, so use the email code. Enter `admin@example.test` (super admin) on `/login`, open Mailpit at [http://localhost:8025](http://localhost:8025) and type the 6-digit code. Any address works; its mail goes only to Mailpit.

Other seeded accounts, all at `example.test`: `member-new`, `member-cont`, `member-lapsed`, `visitor-1`, `visitor-2`, `hacker-1` to `hacker-8`, `judge`, `staff`, `bug-tester`, `volunteer` and `banned`.

### Seed data

- An admin, members (one in the current bootcamp, one lapsed), staff, a volunteer, a banned address and non-members
- Club events and four bootcamp sessions, with workshops and check-ins
- An in-progress hackathon with eight registrations covering every status, two teams and submitted projects
- An open judging setup: challenges, rooms, rubric, judges, entries
- 144 `status_sample` rows for `/status`
- The club project roster

Re-run it from `apps/api` with `go run ./cmd/queryctl seed`. It is safe to repeat. `--scale N` adds more people.

### Guardrails

`tooling/scripts/src/guard-local.ts` runs before `pnpm test`, `pnpm local:up` and the web `dev` script (mail host only). It refuses:

- a `DATABASE_URL` whose host is not `localhost`, `127.0.0.1`, `::1`, `db` or `postgres` (unset passes)
- an SMTP host that is not local or `mailpit`

`ALLOW_NON_LOCAL_SERVICES=1` waives both. `queryctl seed` has its own database check, and deploys (`queryctl migrate up`) are not affected.

The resume and bootcamp buckets are unset locally, so uploads return 503 and never touch Cloud Storage.

## Local database

`pnpm local:up` creates it for you. By hand:

```bash
pgboxdb start
pgboxdb create query_local          # add --ttl 3h for one that expires
cd apps/api
DATABASE_URL=$(pgboxdb url query_local) go run ./cmd/queryctl migrate up
```

Production uses Neon. The schema is the goose migrations in `apps/api/db/migrations`; `migrate status` lists them and `migrate up` applies pending ones. To change it, see [Contributing](./contributing.md#schema-changes).

## Environment

`pnpm local:up` writes the env files for you. By hand, copy `.env.example` to `.env` and `apps/web/.env.local`. The portal needs at least:

```
DATABASE_URL=<output of `pgboxdb url query_local`>
BACKEND_URL=http://localhost:8080
AUTH_SECRET=<random 32+ byte string>
NEXTAUTH_SECRET=<same as AUTH_SECRET>
AUTH_URL=http://localhost:3001
NEXTAUTH_URL=http://localhost:3001
```

Only the Go service reads `DATABASE_URL`. Google and Discord sign-in need their own credentials, and email codes need SMTP (Mailpit locally). All variables: [Environment variables](./operations/environment.md). With access to the `dsgt-website` GCP project, see [GCP setup](./operations/gcp-setup.md).

## Run

```bash
pnpm dev
```

This runs every workspace `dev` task, including the Go service.

| Service | URL | Notes |
| --- | --- | --- |
| Club site and portal | [http://localhost:3001](http://localhost:3001) | Next.js |
| Go backend | [http://localhost:8080](http://localhost:8080) | Connect RPC and file routes. `PORT` defaults to 8080. The site reaches it through `BACKEND_URL` |
| Hacklytics 2027 | [http://localhost:3000](http://localhost:3000) | Astro (port set in `astro.config.mjs`) |

To run one:

```bash
pnpm --filter web dev                 # club site only
pnpm --filter hacklytics2027 dev      # event site only
(cd apps/api && go run ./cmd/server)  # Go service only
```

## Common scripts

| Command | What it does |
| --- | --- |
| `pnpm dev` | All `dev` tasks |
| `pnpm build` | `turbo run build` |
| `pnpm lint` | oxlint; warnings fail |
| `pnpm typecheck` | Type check through Turbo |
| `pnpm test` | Vitest for the TypeScript workspaces |
| `go test ./...` | Go suites, from `apps/api`. Needs `TEST_DATABASE_URL` ([Testing](./operations/testing.md)) |
| `pnpm format` | Prettier write |

Database commands run from `apps/api`:

```bash
go run ./cmd/queryctl migrate up
go run ./cmd/queryctl migrate status
go run ./cmd/queryctl seed
```

## First-admin bootstrap

Staff roles are in the `admin` table, and there is no self-serve signup. Sign in once so your `user` row exists, grant yourself `super_admin` in the database, then appoint others at `/admin/staff`. Locally the seed already makes `admin@example.test` a super admin.

## Troubleshooting

**`DATABASE_URL not set: database operations will fail`**  
The Go service logs this and starts anyway. Its database health check fails and calls that need the database return "Service unavailable. Try again later." Set `DATABASE_URL` and restart.

**OAuth "State cookie was missing"**  
`AUTH_URL` and `NEXTAUTH_URL` must match the origin you open, including the port. Keep the PKCE and state checks on.

**Port already in use**  
The club site uses 3001, Hacklytics 3000 and the Go service 8080.
