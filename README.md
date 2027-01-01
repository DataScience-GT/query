# query

The monorepo for Data Science at Georgia Tech (DSGT): the club site and member portal at [datasciencegt.org](https://datasciencegt.org), the Go backend, and the Hacklytics site.

Only the Go service connects to Postgres. The Hacklytics site is a static export. Club data (membership, events, bootcamp, initiatives) and hackathon data (editions, registration, teams, judging) share one database and are modeled separately.

- Docs: [docs/README.md](./docs/README.md)
- Member-facing overview: [docs/club-project.md](./docs/club-project.md)
- Contributing: [docs/contributing.md](./docs/contributing.md)

## Workspace layout

| Path | Workspace | Role |
| --- | --- | --- |
| `apps/web` | `web` | Public club site and signed-in portal (App Hosting) |
| `apps/hacklytics-2027` | `hacklytics2027` | Hacklytics 2027 site, Astro static build (Firebase Hosting) |
| `apps/api` | `@query/backend` | Go service: Connect RPC, file routes, migrations, queries (private Cloud Run) |
| `apps/cpsat` | none | Python CP-SAT backup solver for the judging schedule |
| `packages/auth` | `@query/auth` | NextAuth: Google, Discord, email codes |
| `packages/core` | `@query/core` | Org, site and time constants |
| `packages/contract` | `@query/contract` | Protobuf files and the generated Connect clients |
| `packages/ui` | `@query/ui` | Design tokens, classes, primitives |
| `packages/event-kit` | `@query/event-kit` | Shared shell and sections for Hacklytics sites |
| `tooling/*` | `@query/*` | Shared lint, format and TypeScript configs, repo scripts |

## Quick start

You need Node 24, Go, Docker (for the local mail inbox) and [PGBoxDB](https://pgboxdb.com) (on Windows, install it inside WSL).

```bash
corepack enable
pnpm install
npm i -g pgboxdb && pgboxdb init   # one time
pnpm local:up                      # database, schema, seed data, Mailpit
pnpm dev                           # both sites and the Go service
```

- Club site and portal: [http://localhost:3001](http://localhost:3001)
- Hacklytics 2027: [http://localhost:3000](http://localhost:3000)

Sign in as `admin@example.test`. The code arrives at [http://localhost:8025](http://localhost:8025). Full setup: [Local test environment](./docs/getting-started.md#local-test-environment-one-command).

Checks:

```bash
pnpm lint
pnpm typecheck
pnpm test
pnpm build
```

## How it fits together

```mermaid
flowchart LR
  visitor["Visitors and members"]
  staff["Admins, scanners, judges"]

  subgraph web["apps/web"]
    pub["Public pages: / /team /events /projects /history /bootcamp /status"]
    portal["Portal: /login /dashboard /club /hacklytics /hackathons /judge"]
    admin["Admin: /admin/*"]
    routes["Route handlers: /api/rpc /api/auth /api/resume /api/bootcamp/materials"]
  end

  hack["apps/hacklytics-2027"]
  go["apps/api (Go)"]
  auth["@query/auth"]
  pg[("Postgres")]

  smtp["SMTP provider"]
  gcs["Cloud Storage: resumes, bootcamp materials, profile photos"]
  oauth["Google and Discord"]
  devpost["Devpost export"]

  visitor --> pub
  visitor --> portal
  visitor --> hack
  staff --> admin
  staff --> portal
  hack -->|"/login?callbackUrl=/hacklytics"| portal
  pub -->|"server-side Connect"| go
  portal --> routes
  admin --> routes
  routes -->|"Connect, identity headers"| go
  routes --> auth
  auth -->|"AuthService"| go
  go --> pg
  auth --> oauth
  go -->|"linking and server roles"| oauth
  auth -->|"6-digit sign-in code"| smtp
  go -->|"other mail"| smtp
  go --> gcs
  devpost -.->|"imported by organisers"| go
```

More: [Architecture](./docs/architecture.md), including [the club and hackathon split](./docs/architecture.md#two-products-one-database).

## Deploy

| Service | Platform | Config |
| --- | --- | --- |
| `web` | Firebase App Hosting | `apphosting.yaml` |
| `@query/backend` | Cloud Run service `query-backend` (private) | `deploy-backend` job in `.github/workflows/ci.yml` |
| `hacklytics2027` | Firebase Hosting target `hacklytics` | `firebase.json` |

GCP project: `dsgt-website`. See [GCP setup](./docs/operations/gcp-setup.md) and [Deployment](./docs/operations/deployment.md).

## License

Apache License 2.0. See [LICENSE](./LICENSE).
