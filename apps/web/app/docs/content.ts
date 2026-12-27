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
    body: "App Router and React 19. Serves the public site and the portal.",
  },
  {
    term: "Connect RPC",
    body: "Typed API from a protobuf contract, served by Go. The browser calls it through `/api/rpc`; server pages call it directly.",
  },
  {
    term: "Go, goose and sqlc",
    body: "The backend in `apps/api`: goose migrations, sqlc queries. Neon in production, PGBoxDB locally.",
  },
  {
    term: "NextAuth v5",
    body: "Google, Discord or an emailed 6-digit code. Database sessions.",
  },
  {
    term: "pnpm and Turborepo",
    body: "One workspace with cached `lint`, `typecheck` and `build`.",
  },
];

export const READ_NEXT: Row[] = [
  {
    term: "Getting started",
    body: "Prerequisites, database, environment, first run.",
    href: "docs/getting-started.md",
  },
  {
    term: "Architecture",
    body: "How the sites and packages fit together.",
    href: "docs/architecture.md",
  },
  {
    term: "Contributing",
    body: "Branches, scripts, tests, schema changes.",
    href: "docs/contributing.md",
  },
  {
    term: "Documentation index",
    body: "Features, judging, operations, glossary.",
    href: "docs/README.md",
  },
];

export const QUICK_START = `# Node 24, pnpm, Go, Docker (for the mail inbox)
pnpm install
npm i -g pgboxdb && pgboxdb init   # one time (in WSL on Windows)
pnpm local:up                      # env files, database, seed data
pnpm dev                           # http://localhost:3001`;

export const TREE = `query/
  apps/
    web/              public site and member portal
      app/(portal)/   signed-in routes, admin, judge, API handlers
      app/(auth)/     sign-in pages
      app/docs/       this page
    hacklytics-2027/  static Hacklytics site
    api/              Go service: Connect RPC, migrations, queries
    cpsat/            backup judging-schedule solver
  packages/
    auth/             NextAuth config, providers, mailer
    contract/         protobuf contract and generated clients
    core/             shared constants, no dependencies
    event-kit/        config and components for Hacklytics sites
    ui/               shared React components
  tooling/            shared lint, format, TypeScript configs and scripts
  docs/               reference docs
  apphosting.yaml     web app hosting config`;

export const PACKAGES: Row[] = [
  {
    term: "@query/auth",
    body: "NextAuth config, providers and mailer.",
    href: "docs/packages/auth.md",
  },
  {
    term: "@query/contract",
    body: "Protobuf definitions and generated clients.",
  },
  {
    term: "@query/ui",
    body: "Shared React components and design tokens.",
    href: "docs/packages/ui.md",
  },
  {
    term: "@query/core",
    body: "Shared constants. No dependencies.",
    href: "docs/packages/core.md",
  },
  {
    term: "@query/event-kit",
    body: "Config and components for Hacklytics sites.",
    href: "docs/apps/event-kit.md",
  },
];

export const REQUEST_PATH: string[] = [
  "The browser calls `/api/rpc/*`. The Next route checks the origin and forwards the call to Go.",
  "Server pages call Go directly with the session attached.",
  "Go records metrics, reads the session, applies rate limits and input checks, checks the role, then validates the request.",
  "A successful write clears the cache keys its method names.",
  "Data comes from Postgres through sqlc.",
];

export const ROUTERS: Row[] = [
  { term: "User, Auth", body: "Profile, portal context, sign-in storage." },
  {
    term: "Member, Semester",
    body: "Joining, profile, pass, staff grants, semesters.",
  },
  { term: "ClubEvent", body: "Club events and QR check-in." },
  {
    term: "Bootcamp",
    body: "Adding the bootcamp, progress, workshops, attendance.",
  },
  {
    term: "Initiative, ClubProject",
    body: "Project applications, proposals, leaders and the public list.",
  },
  { term: "Subteam", body: "Subteams, applications, rosters." },
  { term: "Resume", body: "A member's resume and the staff list." },
  { term: "Discord", body: "Linking Discord." },
  {
    term: "Hackathon, HackathonContent",
    body: "Editions, registration, interest, announcements, results.",
  },
  {
    term: "HackathonAdmin, HackathonCheckIn",
    body: "Applicants, waves, bans, hackathon events, badge scans.",
  },
  { term: "Team", body: "Hackathon teams and project submission." },
  { term: "Points", body: "Points and the point store." },
  {
    term: "Judge, Volunteer",
    body: "Judge and volunteer applications and check-in.",
  },
  {
    term: "JudgingAdmin, JudgingSchedule",
    body: "Judging setup, rooms, schedule.",
  },
  {
    term: "JudgingDesk, JudgingHacker, JudgingResults",
    body: "Grading, hacker claims, results.",
  },
  { term: "Admin", body: "Staff list, roles, analytics." },
  { term: "Status, PublicSite", body: "Status page and public page data." },
];

export const DB_COMMANDS = `cd apps/api
go run ./cmd/queryctl migrate up    # apply goose migrations
go run ./cmd/queryctl seed          # fake local data`;

export const PUBLIC_ROUTES: Row[] = [
  { term: "/", body: "Home." },
  { term: "/team", body: "Team." },
  { term: "/events", body: "Club events. Bootcamp is on `/bootcamp`." },
  { term: "/projects", body: "Current and past club projects." },
  { term: "/history", body: "Club history." },
  { term: "/privacy", body: "What the site collects and who sees it." },
  {
    term: "/bootcamp",
    body: "Fall sessions, or in spring the recordings and syllabus, and how to join.",
  },
  { term: "/status", body: "Uptime and latency." },
  { term: "/docs", body: "This page. Sign-in required." },
];

export const PORTAL_ROUTES: Row[] = [
  {
    term: "/login, /verify",
    body: "Sign in with Google, Discord or an emailed code.",
  },
  { term: "/dashboard, /settings", body: "Member home and profile." },
  {
    term: "/club, /club/bootcamp",
    body: "Membership, pass, events and bootcamp.",
  },
  {
    term: "/initiatives, /lead",
    body: "Apply to projects (2 at most); leader tools.",
  },
  { term: "/subteams", body: "Apply to subteams." },
  {
    term: "/hacklytics, /hackathons",
    body: "Interest, registration, teams, results.",
  },
  { term: "/judge", body: "Judge application and judging desk." },
  {
    term: "/scan, /scan/club",
    body: "Hackathon check-in desk and club door scanner.",
  },
  { term: "/admin", body: "Staff tools." },
];

export const DESIGN: Row[] = [
  {
    term: "Theme",
    body: "Dark by default. Background `#050505`, accent `#00A8A8`.",
  },
  { term: "Type", body: "Geist Sans; Geist Mono for small uppercase labels." },
  { term: "Styling", body: "Tailwind 4. Lucide icons." },
  { term: "Public pages", body: "Shared `Navbar`, `Footer` and `PublicPage`." },
  {
    term: "Portal",
    body: "Liquid-glass CSS and shared primitives from `@query/ui`.",
  },
];

export const HOSTING: Row[] = [
  {
    term: "Web app",
    body: "Firebase App Hosting, configured in `apphosting.yaml`. Node 24, concurrency 80, up to 10 instances.",
    href: "docs/operations/deployment.md",
  },
  {
    term: "query-backend",
    body: "Go on Cloud Run. A push to `main` that changes it runs migrations, then deploys.",
    href: "docs/operations/deployment.md",
  },
  {
    term: "Hacklytics site",
    body: "Static site on Firebase Hosting. No database.",
    href: "docs/apps/hacklytics-2027.md",
  },
  {
    term: "Secrets",
    body: "GCP Secret Manager. `apphosting.yaml` maps the web app's, `ci.yml` the backend's.",
    href: "docs/operations/environment.md",
  },
];

export const BUILD_STEPS: string[] = [
  "`pnpm install`.",
  "`pnpm turbo run build --filter=web`.",
  "Copy the static files into the standalone tree. The build does not touch the database.",
];

export const CI: Row[] = [
  {
    term: "ci.yml",
    body: "Every PR and every push to `main` or `dev`: lint, typecheck, tests, build. Hacklytics previews and deploys run after it passes.",
    href: "docs/operations/ci-cd.md",
  },
  {
    term: "Web app deploy",
    body: "App Hosting builds from the repo, not from `ci.yml`. The `main` ruleset requires the CI check.",
  },
  {
    term: "Go backend",
    body: "Go tests, lint, contract and Docker jobs run in `ci.yml`. It deploys only from `main`, after they pass.",
  },
];

export const SCRIPTS = `pnpm dev          # web, Hacklytics and Go
pnpm build        # turbo run build
pnpm lint         # oxlint, warnings fail
pnpm typecheck    # type check
pnpm test         # Vitest`;
