# Club project: DS@GT website

**query** is the live public website and member portal of [Data Science at Georgia Tech](https://datasciencegt.org) (DS@GT). <!-- pragma: allowlist secret --> Both are one Next.js app (`apps/web`) on one hostname.

This page is not a setup manual. To install, see [Getting started](./getting-started.md). For pull requests, see [Contributing](./contributing.md). Everything else is in [`docs/`](./README.md).

Code owner: Aamogh Sawant ([@aamoghS](https://github.com/aamoghS)), club President.

## Live URLs

| Surface              | URL                                                                                                          |
| -------------------- | ------------------------------------------------------------------------------------------------------------ |
| Public site + portal | [https://datasciencegt.org](https://datasciencegt.org) <!-- pragma: allowlist secret -->                     |
| Sign in              | [https://datasciencegt.org/login](https://datasciencegt.org/login) <!-- pragma: allowlist secret -->         |
| Member home          | [https://datasciencegt.org/dashboard](https://datasciencegt.org/dashboard) <!-- pragma: allowlist secret --> |

`member.datasciencegt.org` does **not** resolve. Do not send people there or put it in copy.

Locally, the app is [http://localhost:3001](http://localhost:3001).

## What members use it for

Members sign in with Google, Discord (if configured) or an emailed code.

| Need                                    | Where                                  |
| --------------------------------------- | -------------------------------------- |
| Join the club (free, one click)         | `/club`                                |
| Club check-in and club pass             | `/club`                                |
| Bootcamp (free optional add-on)         | `/club/bootcamp`, public `/bootcamp`   |
| Club projects (pitch + optional resume) | `/initiatives`                         |
| Staff tools (appointed roles only)      | `/admin`                               |
| Hacklytics interest and registration    | `/hacklytics`                          |

Hacklytics registration does not need a membership.

The portal changes semester by itself. Officers: see [New semester](./new-semester.md).

Public pages, no login:

| Path        | Page                                           |
| ----------- | ---------------------------------------------- |
| `/`         | Home                                           |
| `/team`     | Executive board                                |
| `/events`   | Public events                                  |
| `/projects` | Projects                                       |
| `/history`  | Club history                                   |
| `/bootcamp` | Bootcamp                                       |
| `/status`   | [Status page](./features/status.md)            |

More: [Main website](./apps/web.md). Club and hackathon vocabulary: [Glossary](./glossary.md).

## Club projects (the roster on the site)

`/` and `/projects` read the roster from the `club_project` table. Staff add and edit cards under **Projects on the website** on the Club projects page (`/admin/initiatives`). The slug is made from the name when a card is added and never changes. The form cannot set `initiative_id`.

| Column          | What it does                                                           |
| --------------- | ---------------------------------------------------------------------- |
| `status`        | `active`, `revived`, `needs_lead`, or `past`. Only `past` drops out of the current roster |
| `lead_name`     | Free text, so you can name a lead who has never signed in              |
| `initiative_id` | The portal initiative that members apply to, if there is one           |
| `join_url`      | A project's own https sign-up page (ARC)                               |
| `is_published`  | Untick to take a card off the site without deleting it                 |
| `term`          | A label such as `Fall 2026`. It decides when the card shows, see below |

Where a card links:

- A card with an `initiative_id`, or with status `needs_lead`, links to `/initiatives`.
- Any other card links to its `join_url` if that is an https page and not a Google Form. Otherwise it links to `/initiatives`.

On `/initiatives`, a signed-in member says why they want to join and may attach a PDF resume. The leader accepts or declines on `/lead`. A member who wants to lead a project proposes it on `/initiatives`.

### A semester's projects open with one switch

Projects are prepared 45 days ahead: from about November 21 for spring and June 10 for fall (`membership.ProjectsTerm`). That semester stays closed until an admin presses **Open ... projects** on the Semester page (`/admin/semester`). An open semester is a row of `club_project_opening`.

- A card whose `term` names a semester is on the website only once that semester has been opened, and never while it is later than the one being prepared.
- A card with no `term` is always listed. Mark finished ones `past`.
- While the semester is closed, the website shows no apply or lead links, and the portal lists nothing to join and refuses new applications. Leaders can still create, edit, open and decide. Existing applications and accepted members stay.
- The switch only opens or closes the semester being prepared. A past semester that was never opened stays hidden until you change its cards' `term`.

### Seed the roster locally

Run this from `apps/api`, with `DATABASE_URL` set to a local database. It loads all the fake data, including the Fall 2026 roster, and refuses a database that is not local.

```bash
go run ./cmd/queryctl seed
```

The roster seed (`apps/api/internal/seed/roster.go`) upserts on `slug` and never deletes, so you can run it again. It also creates the initiatives behind the cards, led by the seeded admin.

## Current status

This is live production. A broken PR can take down joining, login or event check-in.

- Hosted on Firebase App Hosting (web) and Cloud Run (Go)
- GCP project: `dsgt-website`
- Database: Neon (Postgres)

## How the repo is laid out

| Path                   | What it is                                           |
| ---------------------- | ---------------------------------------------------- |
| `apps/web`             | Public club site and the signed-in portal            |
| `apps/hacklytics-2027` | Hacklytics 2027 marketing site (static, no database) |
| `apps/api`             | Go service: API, membership rules, schema            |
| `apps/cpsat`           | Solver service for judging                           |
| `packages/auth`        | Sign-in (NextAuth)                                   |
| `packages/contract`    | Protobuf API definitions and generated clients       |
| `packages/core`        | Values every workspace shares                        |
| `packages/ui`          | Shared React components                              |
| `packages/event-kit`   | Shared source for Hacklytics event sites             |

Club operations (membership, events, bootcamp, projects) and hackathon editions share one database but are separate domains. Do not hang club tables off a hackathon row.

How the pieces connect: [Architecture](./architecture.md).

## Older repos (do not revive)

The live product is **this** repo (`DataScience-GT/query`). Do not open feature work in these or move traffic back to them.

| Repo                                                                                                  | What it was               |
| ----------------------------------------------------------------------------------------------------- | ------------------------- |
| [DataScience-GT/datascience-gt.github.io](https://github.com/DataScience-GT/datascience-gt.github.io) | Earlier website and portal |
| [DataScience-GT/dsgt-member-portal](https://github.com/DataScience-GT/dsgt-member-portal)             | Earlier member portal     |

## How to help

Safe first work:

1. **Public content.** Make `/team`, `/projects` and `/events` match the current board and programs.
2. **Docs.** Fix anything that makes a new contributor guess.
3. **Small UI bugs.** Layout, dead links, copy and accessibility on pages you can run locally.
4. **Tests.** Fill gaps in the Vitest or Go suites ([Testing](./operations/testing.md)).

Changes to **auth** or **production deploys** need an exec's review. Do not merge one on a student PR alone. This covers sign-in (NextAuth, OAuth, email code), secrets, `apphosting.yaml`, Firebase Hosting, and anything that writes the production schema.

Club events and working time are after **6:30 PM ET**. Questions: [hello@datasciencegt.org](mailto:hello@datasciencegt.org) or Aamogh.

## How to join or contribute

1. Read [Contributing](./contributing.md) and [Getting started](./getting-started.md).
2. Branch from `dev`. `main` is production.
3. Open the pull request against `dev` in `DataScience-GT/query`. `dev` is what ships to `main`.
4. Never commit secrets (`.env`, OAuth client secrets, SMTP passwords, production `DATABASE_URL`). If you pasted a secret into a PR, say so at once. Deleting it in a new commit does not remove it from history.
