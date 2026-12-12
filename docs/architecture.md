# Architecture

**query** is a pnpm + Turborepo monorepo. Two sites (the Next.js portal and an Astro marketing site) and a Go backend (`sites/backend`) sit beside five internal packages. Club operations and hackathon operations share one Postgres database, which only the Go backend connects to, but are modeled as separate domains.

```
┌─────────────────────────────────────────────────────────────┐
│                     sites/hacklytics2027                    │
│              Static marketing site (Firebase Hosting)       │
│         Interest CTA → portal /login?callbackUrl=/hacklytics│
└────────────────────────────┬────────────────────────────────┘
                             │ absolute URL
┌────────────────────────────▼────────────────────────────────┐
│                       sites/mainweb  (web)                  │
│  Public pages          Portal route group `(portal)`        │
│  / /team /events       /login /dashboard /admin /judge …    │
│                             │                               │
│                    /api/rpc   /api/auth  /api/webhooks      │
└──────────┬──────────────────┴───────────────┬───────────────┘
           │                                  │
    ┌──────▼──────┐                    ┌──────▼──────┐
    │sites/backend│◄── AuthService ────│ @query/auth │
    │ Go, Connect │                    │  NextAuth   │
    └──────┬──────┘                    └─────────────┘
           │
    ┌──────▼──────┐
    │  Postgres   │  pgx pool → Neon / local Postgres
    └─────────────┘
```

`@query/ui` is the shared design system: class strings, CSS tokens and React primitives. Source-only (no build step); mainweb transpiles it. It is not on the request path.

`@query/event-kit` is the shared kit for the Hacklytics event sites: the page shell, navbar, footer and content sections, driven by one `defineEvent` config per edition. Source-only; each Astro site compiles it. See [Event kit](./sites/event-kit.md).

## Monorepo map

How the workspaces depend on each other. Solid lines are runtime dependencies, dotted lines are dev-time configs. `hacklytics2027` depends only on `@query/event-kit`.

```mermaid
flowchart TD
  web["web (sites/mainweb)"]
  hack["hacklytics2027 (sites/hacklytics2027)"]
  contract["@query/contract"]
  auth["@query/auth"]
  core["@query/core"]
  ui["@query/ui"]
  kit["@query/event-kit"]
  subgraph tooling["tooling"]
    oxlint["@query/oxlint-config"]
    prettier["@query/prettier-config"]
    tsconfig["@query/tsconfig"]
  end

  web --> auth
  web --> contract
  web --> core
  web --> ui
  hack --> kit
  auth --> contract
  auth --> core
  web -.-> oxlint
  web -.-> tsconfig
  ui -.-> oxlint
  ui -.-> tsconfig
  kit -.-> oxlint
  kit -.-> tsconfig
  auth -.-> tsconfig
  contract -.-> tsconfig
  core -.-> oxlint
  core -.-> tsconfig
  oxlint -.-> prettier
  prettier -.-> tsconfig
  hack ~~~ web
```

## Package layers

Each workspace's `turbo.json` gives it a layer tag. The root `turbo.json` says which layers may depend on which, and CI runs `pnpm turbo boundaries` to enforce it. The check also fails on any import that a workspace's `package.json` doesn't declare, and on any import that reaches into another workspace by relative path.

| Tag | Workspaces | May depend on |
| --- | --- | --- |
| `core` | `packages/core` | nothing in the workspace: no `app`, `service`, `data`, `ui` or `static` dependency. Every other layer may depend on it |
| `app` | `sites/mainweb`, `sites/hacklytics2026`, `sites/hacklytics2027` | anything; nothing may depend on an app |
| `static` | the two Astro sites, on top of `app` | not `data` or `service`: the event sites ship with no database or server code |
| `service` | `packages/auth`, `packages/contract` | `data`, not `ui` or `app` |
| `data` | none today (`packages/db` went with the move to Go; the tag stays in the root `turbo.json`) | not `service`, `ui` or `app` |
| `ui` | `packages/ui`, `packages/event-kit` | not `data`, `service` or `app` |

`@query/core` is the one place for values that more than one workspace needs, such as the site origin, the social links and the time units. It has no runtime dependencies, so the event sites can import it where they cannot import `data` or `service`.

`tooling/*` is untagged, so it is unrestricted. A new package needs a `turbo.json` with `"extends": ["//"]` and one of these tags. Without a tag, no layer rule applies to it.

## Two products, one database

The schema is split on purpose. Mixing them previously made membership vanish when a new hackathon edition was drafted.

### Club

Year-round DSGT operations. **Not** scoped to a hackathon row.

- Membership (`member`, `membership_history`) — one paid year per person, defined by start/end dates
- Club events and QR check-in (`event`, `event_check_in`)
- Bootcamp sessions are `event` rows with `bootcamp_week` + `bootcamp_term`. The generated `event.kind` column (`club` or `bootcamp`) tells them apart
- Bootcamp workshop material (`bootcamp_workshop`, one row per week) joins those events on `(term, week)`; the ZIPs are in Cloud Storage and downloads are gated on the workshop's own term — see [Bootcamp materials](./bootcamp-materials.md)
- Initiatives (`initiative`, `initiative_application`) led by `project_leader`
- Stripe payments and account linking

Club benefits (portal `/club`, bootcamp, initiatives) gate on a **paid, unexpired** membership. A `member` row that has lapsed is not treated as active.

### Hackathon

Edition-scoped event operations. Everything hangs off `hackathon`.

- Editions, interest list, registration, teams, project submission
- Weekend schedule (`hackathon_event`) and badge scans
- Judge roster (`judge`, `judge_assignment`): applications and approval
- Judging: room-based judging with Devpost import — `judging_*` tables (`sites/backend/db/migrations`). The older pool-dispatch tables (`judging_project`, `judge_vote`, `hackathon_result`) are retired and kept for past editions' results
- Points: `hackathon_event` points, staff adjustments and the point store (`sites/backend/internal/points`)
- Event check-in rules: nobody is checked into two events that run at the same time, or into two less than 30 minutes apart (meals are exempt). `points.RecordEventAttendance` (`sites/backend/internal/points/attendance.go`) enforces this for pass scans, event codes and manual check-in
- Check-in rule-break flags: each refused attempt is recorded (`hackathon_check_in_flag`, `sites/backend/internal/checkin/flags.go`) and shown in judging on the hacker's team, in full to organisers and as a bare marker to judges. Organisers decide whether to pull the team from prizes (`judging_entry.prize_ineligible_at`). A flag outlives the events it names (deleting one clears its id and the organiser view shows "A deleted event"). Hackers never see flags, and they stay out of public and cached payloads
- Announcements and acceptance waves

Hackathon participation is **open to non-members**. Membership is not a registration requirement.

`membership.CurrentHackathonID` (`sites/backend/internal/membership/hackathon.go`) is the single definition of “the current edition”: an in-progress event if one exists, otherwise the newest edition whose status is not `draft` or `announced`. Drafting next year must not retarget memberships, portal gates, or club check-in.

## Request path (mainweb)

1. Next.js App Router in `sites/mainweb`.
2. `proxy.ts` sets Cache-Control (private `no-store` on authenticated prefixes). It does not mint ETags.
3. The browser calls `/api/rpc/*` with generated Connect clients (`lib/rpc/client.tsx`). The Next route (`lib/rpc/forward.ts`) forwards the call to the private Go service under `/rpc` and nothing else, with the identity headers (`x-query-*`: the Auth.js session token, the judging guest cookie, the client IP resolved from `X-Forwarded-For`) that only the Next server sets. Server components call Go the same way (`lib/rpc/server.ts`; `lib/rpc/public.ts` for prerendered pages).
4. In Go (`sites/backend/internal/rpc`), the interceptors run outermost first: metrics, failures, authenticate (reads the session row the header names), the guards (flood and rate limits, input size cap and markup scrub, cache eviction after a write), then authorize and request validation (protovalidate).
5. Every method carries an access option in `packages/contract/proto/query/v1/options.proto`. The server refuses to start when one does not.
6. The access levels are `ACCESS_PUBLIC`, `ACCESS_SIGNED_IN`, `ACCESS_SCANNER`, `ACCESS_PROJECT_LEADER`, `ACCESS_ADMIN`, `ACCESS_SUPER_ADMIN` and `ACCESS_INTERNAL` (served under `/internal`, to the Next server only). `ACCESS_SCANNER`, `ACCESS_PROJECT_LEADER`, `ACCESS_ADMIN` and `ACCESS_SUPER_ADMIN` are the role gates. There is no access level that skips a role check.

The same path as a sequence. Public methods run the flood guard and the public rate limit; the others check the session and the authenticated rate limit instead. Cache eviction only happens for successful writes.

```mermaid
sequenceDiagram
  autonumber
  participant B as Browser
  participant N as Next.js (sites/mainweb)
  participant F as /api/rpc (lib/rpc/forward.ts)
  participant G as Go interceptors
  participant H as Service handler
  participant P as Postgres

  B->>N: Request page (proxy.ts sets Cache-Control)
  N-->>B: HTML and client bundle
  B->>F: Connect call
  F->>G: Forward to /rpc with x-query-* identity headers
  G->>G: metrics, failures, authenticate (session row from the header)
  G->>G: guards: public = input check then flood guard and public limit; others = authenticated limit then input check
  G->>G: authorize: the method's access level, then protovalidate
  G->>H: Run method
  H->>P: Query or mutation (sqlc)
  P-->>H: Rows
  H-->>G: Response
  G->>G: Successful write evicts the cache keys its method names
  G-->>B: Response
```

## Auth

NextAuth v5 (`next-auth@5` beta) with a **database session** strategy: its adapter (`packages/auth/src/adapter.ts`) stores users, accounts, sessions and verification tokens through the Go `AuthService` (`packages/contract/proto/query/v1/authjs.proto`, `sites/backend/internal/rpc/authjs`). With no `BACKEND_URL` it falls back to JWT.

Providers:

- Google (always registered; PKCE + state)
- Discord (only if both client id and secret are set; `identify email` scope, verified email only, no roles)
- Email 6-digit code via nodemailer (CSPRNG, 10-minute TTL, previous codes deleted)

On every successful sign-in, `membership.LinkPaidPaymentByVerifiedEmail` (`sites/backend/internal/membership/grant.go`) claims a paid-but-unlinked Stripe payment for that verified address and grants membership. Failures are swallowed so a membership glitch cannot block login.

## Payments

Stripe Checkout and Payment Intents both exist. Amounts are defined in Go (`sites/backend/internal/membership/pricing.go`), which checks them on the claim paths; `sites/mainweb/lib/pricing.ts` only labels them in the UI:

| Product | Cents |
| --- | --- |
| Annual membership | `2500` ($25) |
| Bootcamp add-on (on top of membership) | `1000` ($10) |
| Max charge treated as membership | `10000` |

The webhook is `sites/mainweb/app/(portal)/api/webhooks/stripe/route.ts`. Linking can also happen from the portal (`StripeService.LinkAccount`, `StripeService.AttemptAutoLink`) and at sign-in.

## Caching

`sites/backend/internal/cache` is an **in-memory TTL cache** per Go process. Role and ban lookups are cached for a minute (`internal/auth/store.go`). A write method names the key patterns it evicts in its `evicts` option (`options.proto`), and a successful call deletes them; a write with none evicts nothing. Cloud Run concurrency 80 shares one cache within an instance.

### Shared Redis (optional)

With `UPSTASH_REDIS_REST_URL` and `UPSTASH_REDIS_REST_TOKEN` set on the Go service (`sites/backend/internal/upstash`), two things become shared across its Cloud Run instances. Unset, nothing below applies and behaviour is the in-memory one above.

- **Cache invalidation.** Values stay in each instance's memory (they hold Dates and are read synchronously in ~60 places, so they are not stored in Redis). A `delete` or `deletePattern` is also appended to a Redis stream (`query:<prefix>:cache:inv`); every instance polls it every 2 seconds and applies the same delete. A write on one instance is visible on all within about 2 seconds, and async reads (`getOrSet`) catch up first if an instance has not polled lately. TTLs still bound everything else. Code: `sites/backend/internal/cache/bus.go`.
- **Rate limits.** `ratelimit.Shared` (`sites/backend/internal/ratelimit/shared.go`) counts in Redis (fixed window, key `query:<prefix>:rl:<id>:<window>`) instead of per instance. It guards the low-volume abuse-prone endpoints (interest, draft saves, points code, judging invite, announcement test send, the sign-in code limits, and the resume and bootcamp file routes). The per-call limiter and flood guard stay in memory. `<prefix>` is `CACHE_PREFIX`, else the Cloud Run service name.
- **Not in Redis:** sessions, tokens, secrets, cached rows. The role cache is in the process cache, so it gains cross-instance invalidation once a role change deletes its key.

**Failure mode.** Every Redis call has a 250 ms timeout and no retries. On error or timeout, rate limits fall back to the in-memory limiter (fail open) and the cache keeps working per instance; after a failed poll the instance drops its whole cache once Redis returns, since it may have missed deletes. One `[Redis] ... falling back to in-memory` line is logged per minute at most. The site never depends on Redis being up.

**Verify.** `/api/ping` reports `"cache":"redis"` when configured. To see invalidation: change something cached (for example a member's status) on one instance and watch Upstash's data browser for a new entry in the `...:cache:inv` stream.

## Deployment split

| Surface | Where it runs | Output |
| --- | --- | --- |
| `sites/mainweb` | Firebase App Hosting / Cloud Run (`apphosting.yaml`) | Next `standalone` |
| `sites/backend` | Cloud Run service `query-backend`, private: only mainweb's runtime service account may call it (`deploy-backend` job in `.github/workflows/ci.yml`; see [Deployment](./operations/deployment.md#go-backend--cloud-run)) | Go container image (`sites/backend/Dockerfile`: `/server`, `/queryctl`) |
| `sites/hacklytics2027` | Firebase Hosting target `hacklytics` | Astro static build (`astro build` writes `out/`) |
| `sites/hacklytics2026` | Not built or deployed by CI (archived, kept in the repo) | Astro static output (`astro build` writes `out/`) |

The event site does not talk to the database. Interest and registration live on the portal; the marketing site links to `/login?callbackUrl=/hacklytics`.

## What is not in this repo

- `packages/consts` is mentioned in older notes and is **not** a workspace today.
- `graphify-out/` exists only while an agent has built a code graph for a task. It is gitignored and never committed. See `AGENTS.md`.
