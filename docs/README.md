# Documentation

Docs for **query**, the Data Science at Georgia Tech (DSGT) monorepo.

| Document | What it covers |
| --- | --- |
| [Club project](./club-project.md) | The live site, its users, status, how to help |
| [New semester](./new-semester.md) | For officers: what changes by itself each semester and what to get ready |
| [Getting started](./getting-started.md) | Prerequisites, local Postgres, env vars, first `pnpm dev` |
| [Architecture](./architecture.md) | How the sites and packages fit together |
| [Contributing](./contributing.md) | Branches, scripts, tests, schema changes |
| [Conventions](./conventions.md) | Repo rules, for people and coding agents |
| [Environment variables](./operations/environment.md) | Every env var the services read |
| [GCP setup](./operations/gcp-setup.md) | Log in to the GCP and Firebase project |
| [Deployment](./operations/deployment.md) | App Hosting, Cloud Run, Firebase Hosting, secrets |
| [CI/CD](./operations/ci-cd.md) | GitHub Actions, Dependabot, branch automation |
| [Security](./operations/security.md) | Auth, access levels, rate limits, CSP, input checks |
| [Data retention](./operations/data-retention.md) | What is kept, for how long, the daily cleanup |
| [Testing](./operations/testing.md) | Vitest and Go suites |
| [Tooling](./tooling.md) | Shared configs, Turbo, versions, releases |
| [Glossary](./glossary.md) | Club and hackathon terms |

## Features

| Document | What it covers |
| --- | --- |
| [Membership](./features/membership.md) | Accounts, profiles, joining, the bootcamp add-on, portal context |
| [Club events](./features/events.md) | Club events and check-in |
| [Points](./features/points.md) | Points and the point store |
| [Teams](./features/teams.md) | Teams, subteams, initiatives |
| [Admin](./features/admin.md) | Admin tools |
| [Email](./features/email.md) | Mass sends and limits |
| [Status](./features/status.md) | Status page, metrics, latency |
| [Hackathons](./features/hackathons.md) | Editions, registration, interest, bans, announcements, events |
| [Discord link](./features/discord.md) | Linking Discord, roles, flowers |
| [Judge portal](./features/judge-portal.md) | Judge accounts, applications, the judge portal |
| [Resume book](./resume-book.md) | Member uploads, staff views, limits |
| [Bootcamp materials](./bootcamp-materials.md) | Weekly workshop ZIPs: access, publishing, storage |

## Hackathon judging

| Document | What it covers |
| --- | --- |
| [Overview](./judging/README.md) | Judging lifecycle |
| [Setup](./judging/setup.md) | Config, challenges, Devpost import, rooms, judges, checklist |
| [Judging day](./judging/judging-day.md) | Desk, itinerary, queue judging, claims, takeover, notify |
| [Scoring and results](./judging/scoring-and-results.md) | Scoring, calibration, deliberation, placements |
| [Scheduler](./judging/scheduler.md) | Room-judging scheduler |
| [Adaptive judging](./judging/adaptive.md) | Setup advice, timing, live re-balance |
| [Simulations](./judging/simulations.md) | Load simulations and results |
| [Repo check](./judging/repo-check.md) | Checking submitted repositories |

## Packages

| Document | Workspace | Role |
| --- | --- | --- |
| [Auth](./packages/auth.md) | `@query/auth` | NextAuth, providers, mailer |
| [Core](./packages/core.md) | `@query/core` | Org, site and time constants |
| [UI](./packages/ui.md) | `@query/ui` | Design tokens, class strings, React primitives |
| [Event kit](./apps/event-kit.md) | `@query/event-kit` | Shared shell, sections and config for Hacklytics sites |

## Sites

| Document | Workspace | Role |
| --- | --- | --- |
| [Main website](./apps/web.md) | `web` | Public club site and signed-in portal |
| [Hacklytics 2027](./apps/hacklytics-2027.md) | `hacklytics2027` | Static event site |
| [New edition](./apps/new-edition.md) | `pnpm turbo gen hacklytics` | Start a Hacklytics year |
