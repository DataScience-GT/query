// Copy for /docs. The repo's docs/ folder is the source of truth; this page is
// the short version, and each topic links to the long one on GitHub. Update
// the numbers here when docs/ changes (router count, schema files).

export type DocSection =
  "overview" | "architecture" | "api" | "database" | "frontend" | "deployment";

export const SECTIONS: { id: DocSection; label: string }[] = [
  { id: "overview", label: "Overview" },
  { id: "architecture", label: "Architecture" },
  { id: "api", label: "API" },
  { id: "database", label: "Database" },
  { id: "frontend", label: "Frontend" },
  { id: "deployment", label: "Deployment" },
];

export const REPO_URL = "https://github.com/DataScience-GT/query";

// Paths are relative to the repo root, on the dev branch.
export const repoLink = (path: string) => `${REPO_URL}/blob/dev/${path}`;

// term is rendered with `code` spans; body may contain them too.
export type Row = { term: string; body: string; href?: string };

export const STACK: Row[] = [
  {
    term: "Next.js 16",
    body: "App Router and React 19. One app serves the public site and the signed-in portal.",
  },
  {
    term: "Connect RPC",
    body: "Typed API from a protobuf contract. The Go backend serves it; the browser reaches it through `/api/rpc` and server pages call it directly.",
  },
  {
    term: "Go, goose and sqlc",
    body: "The backend in `apps/api`. Schema is goose migrations, queries are sqlc. Neon in production, Docker Postgres locally.",
  },
  {
    term: "NextAuth v5",
    body: "Google, Discord and a 6-digit code sent by email. Database sessions.",
  },
  {
    term: "Stripe",
    body: "Membership and bootcamp payments through Checkout, Payment Intents and a webhook.",
  },
  {
    term: "pnpm and Turborepo",
    body: "One workspace, cached `lint`, `typecheck` and `build` tasks.",
  },
];

export const READ_NEXT: Row[] = [
  {
    term: "Getting started",
    body: "Prerequisites, local Postgres, environment, first run.",
    href: "docs/getting-started.md",
  },
  {
    term: "Architecture",
    body: "How the sites and packages fit together, with diagrams.",
    href: "docs/architecture.md",
  },
  {
    term: "Contributing",
    body: "Branches, scripts, tests and review expectations.",
    href: "docs/contributing.md",
  },
  {
    term: "Documentation index",
    body: "Features, judging, operations and glossary.",
    href: "docs/README.md",
  },
];

export const QUICK_START = `# Node 24 and pnpm (see packageManager in package.json)
pnpm install
pnpm local:up db            # Postgres, goose migrations and seed data

# Create .env with the names in docs/operations/environment.md

pnpm --filter web dev       # http://localhost:3001`;

export const TREE = `query/
  apps/
    web/              public site and member portal (workspace "web")
      app/(portal)/   signed-in routes, admin, judge, API handlers
      app/(auth)/     sign-in and sign-in error pages, without the portal data stack
      app/docs/       this page
    hacklytics-2026/  static site for the 2026 edition
    hacklytics-2027/  static marketing site for the hackathon
    api/              Go service: Connect RPC, goose migrations, sqlc queries
    cpsat/            judging schedule solver, run by the backend
  packages/
    auth/             NextAuth config, providers, mailer
    contract/         protobuf contract and generated Connect clients
    core/             club identity and shared constants, no dependencies
    event-kit/        typed event config and components for Hacklytics sites
    ui/               shared React components
  tooling/            shared oxlint, Prettier, TypeScript configs and repo scripts
  docs/               reference docs
  apphosting.yaml     Firebase App Hosting config for mainweb`;

export const PACKAGES: Row[] = [
  {
    term: "@query/auth",
    body: "NextAuth configuration, providers and the email mailer.",
    href: "docs/packages/auth.md",
  },
  {
    term: "@query/contract",
    body: "Protobuf definitions and the generated TypeScript clients.",
  },
  {
    term: "@query/ui",
    body: "Small shared component library. Not on the request path.",
    href: "docs/packages/ui.md",
  },
  {
    term: "@query/core",
    body: "Club identity and shared constants, with no dependencies.",
    href: "docs/packages/core.md",
  },
  {
    term: "@query/event-kit",
    body: "Typed event config and components for the Hacklytics sites.",
    href: "docs/apps/event-kit.md",
  },
];

export const REQUEST_PATH: string[] = [
  "The browser calls `/api/rpc/*`. The Next route checks the origin and session, then forwards the call to Go.",
  "Server pages call the Go backend directly with the session attached.",
  "Go runs metrics, then authentication, then the guards (flood, rate limit, input size and markup scrub), then the role check, then protovalidate.",
  "A write that succeeds evicts the cache keys its method names.",
  "The service queries Postgres through sqlc and returns a typed result.",
];

export const ROUTERS: Row[] = [
  { term: "user", body: "Session user, portal context, profile and image." },
  { term: "member", body: "Membership profile, pass, staff grant and revoke." },
  { term: "events", body: "Club events and QR check-in." },
  { term: "bootcamp", body: "Member progress and staff attendance." },
  {
    term: "initiative",
    body: "Club projects: applications, proposals, leaders.",
  },
  { term: "subteam", body: "Subteams, applications and rosters." },
  { term: "resume", body: "A member's own resume and the staff list." },
  {
    term: "stripe",
    body: "Checkout, Payment Intents, account linking, reconcile.",
  },
  {
    term: "hackathon",
    body: "Editions, registration, interest, events, content, announcements.",
  },
  { term: "team", body: "Hackathon teams and project submission." },
  {
    term: "points",
    body: "Hackathon points, adjustments and the point store.",
  },
  { term: "judge", body: "Judge roster: apply, approve, remove." },
  {
    term: "judging",
    body: "Room judging: admin, schedule, desk, hacker and results.",
  },
  { term: "admin", body: "Staff directory, role changes, analytics." },
];

export const DB_COMMANDS = `cd apps/api
go run ./cmd/queryctl migrate up    # apply goose migrations
go run ./cmd/queryctl seed          # fake local data`;

export const PUBLIC_ROUTES: Row[] = [
  { term: "/", body: "Home." },
  { term: "/team", body: "Team." },
  {
    term: "/events",
    body: "Club events. Bootcamp sessions are not listed here.",
  },
  { term: "/projects", body: "Current and past club projects." },
  { term: "/history", body: "Club history." },
  { term: "/bootcamp", body: "The current term's sessions and how to join." },
  { term: "/status", body: "Uptime and latency from real traffic." },
  { term: "/docs", body: "This page. Requires a signed-in session." },
];

export const PORTAL_ROUTES: Row[] = [
  {
    term: "/login, /verify",
    body: "Sign in with Google, Discord or an emailed code.",
  },
  { term: "/dashboard, /settings", body: "Member home and profile." },
  { term: "/club", body: "Membership, pass and club events." },
  {
    term: "/initiatives, /lead",
    body: "Browse and apply; project leader tools.",
  },
  {
    term: "/hacklytics, /hackathons",
    body: "Interest, registration, teams and results.",
  },
  { term: "/submit", body: "Project submission for team captains." },
  { term: "/judge", body: "Judge application and the judging desk." },
  { term: "/scan", body: "QR scanning for staff and volunteers." },
  { term: "/admin", body: "Staff tools. Appointed roles only." },
];

export const DESIGN: Row[] = [
  {
    term: "Theme",
    body: "Dark by default. Page background `#050505`, accent teal `#00A8A8`.",
  },
  {
    term: "Type",
    body: "Geist Sans for text, Geist Mono for small uppercase labels.",
  },
  { term: "Styling", body: "Tailwind 4 utilities. Icons from Lucide." },
  {
    term: "Public pages",
    body: "Shared `Navbar`, `Section` and `Footer` components, as on this page.",
  },
  {
    term: "Portal",
    body: "Liquid-glass CSS and the `LiquidGlass` component in `components/portal`.",
  },
];

export const HOSTING: Row[] = [
  {
    term: "mainweb",
    body: "Firebase App Hosting on Cloud Run, configured in `apphosting.yaml`. Node 24, concurrency 80, up to 10 instances.",
    href: "docs/operations/deployment.md",
  },
  {
    term: "query-backend",
    body: "The Go service on Cloud Run. `deploy-backend` in `ci.yml` runs on a push to `main` and applies goose migrations before the new revision starts.",
    href: "docs/operations/deployment.md",
  },
  {
    term: "hacklytics2027",
    body: "Static export on Firebase Hosting. It never talks to the database.",
    href: "docs/apps/hacklytics-2027.md",
  },
  {
    term: "Secrets",
    body: "GCP Secret Manager, mapped in `apphosting.yaml`. Names only are documented.",
    href: "docs/operations/environment.md",
  },
];

export const BUILD_STEPS: string[] = [
  "`pnpm install`.",
  "`pnpm turbo run build --filter=web`.",
  "Copy `.next/static` (and `public` if present) into the standalone tree. The build does not touch the database.",
];

export const CI: Row[] = [
  {
    term: "ci.yml",
    body: "On every pull request and push to `main` or `dev`: lint, typecheck, test, build. The Hacklytics preview and live deploys run after it passes.",
    href: "docs/operations/ci-cd.md",
  },
  {
    term: "mainweb deploy",
    body: "Not part of `ci.yml`. App Hosting builds from the repo itself, so require the CI check on `main`.",
  },
  {
    term: "Go backend",
    body: "Go test, Go lint, the contract check and the Docker image are jobs in `ci.yml`. Deploy backend runs only on a push to `main`, after those pass.",
  },
];

export const SCRIPTS = `pnpm dev          # every workspace dev task
pnpm build        # turbo run build
pnpm lint         # oxlint, zero warnings allowed
pnpm typecheck    # tsrs --noEmit
pnpm test         # Vitest`;
