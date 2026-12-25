# Architecture

**query** is a pnpm and Turborepo monorepo. Only the Go backend connects to Postgres. Hosting is in [Deployment](./operations/deployment.md).

| Part | What it is |
| --- | --- |
| `apps/web` | Next.js club site and portal. The portal is the `(portal)` route group, not a separate app. |
| `apps/hacklytics-2027` | Static Astro event site. No database. Its register and interest links go to the portal at `/login?callbackUrl=/hacklytics`. |
| `apps/api` | Go backend (Connect RPC). Private Cloud Run service: only the web app's service account may call it. |
| `@query/auth` | NextAuth. Stores users and sessions through the backend's `AuthService`. |
| `@query/ui` | Design system: class strings, CSS tokens, React primitives. Source only; `apps/web` transpiles it. |
| `@query/event-kit` | Page shell, navbar, footer and sections for Hacklytics sites, one `defineEvent` config per edition. Source only. See [Event kit](./apps/event-kit.md). |

## Monorepo map

Runtime dependencies. Workspaces also use the shared configs in `tooling/` as dev dependencies.

```mermaid
flowchart TD
  web["web (apps/web)"]
  hack["hacklytics2027"]
  auth["@query/auth"]
  contract["@query/contract"]
  core["@query/core"]
  ui["@query/ui"]
  kit["@query/event-kit"]

  web --> auth
  web --> contract
  web --> core
  web --> ui
  auth --> contract
  auth --> core
  hack --> kit
  hack --> core
```

## Package layers

Each workspace's `turbo.json` gives it a layer tag, and the root `turbo.json` says which layers may depend on which. CI runs `pnpm turbo boundaries`. It also fails on an import that `package.json` does not declare, or one that reaches into another workspace by relative path.

| Tag | Workspaces | Rule |
| --- | --- | --- |
| `core` | `packages/core` | No `app`, `service`, `ui` or `static` dependency |
| `app` | `apps/web`, `apps/hacklytics-2027` | No app, `service` or `ui` workspace may depend on it |
| `static` | `apps/hacklytics-2027` | No `service` dependency: no database or server code |
| `service` | `packages/auth`, `packages/contract` | No `ui` or `app` dependency |
| `ui` | `packages/ui`, `packages/event-kit` | No `service` or `app` dependency |

- Put values that more than one workspace needs (site origin, social links, time units) in `@query/core`. It has no runtime dependencies, so event sites can import it.
- A new package needs a `turbo.json` with `"extends": ["//"]` and one of these tags. Without a tag, no rule applies to it.
- `tooling/*` is untagged.

## Two products, one database

Club and hackathon data are modeled separately. Do not tie club data to a hackathon row: doing that once made memberships vanish when a new edition was drafted.

### Club

Year-round. Not scoped to a hackathon.

- Membership (`member`, `membership_history`): free, one year per person, with start and end dates.
- Club events and QR check-in (`event`, `event_check_in`).
- Bootcamp sessions are `event` rows with `bootcamp_week` and `bootcamp_term`. The generated `event.kind` column is `club` or `bootcamp`.
- Bootcamp materials (`bootcamp_workshop`, one row per week) match sessions on `(term, week)`. See [Bootcamp materials](./bootcamp-materials.md).
- Initiatives (`initiative`, `initiative_application`), led by a `project_leader`.
- Bootcamp add-on (`member.bootcamp_term`): free, one semester at a time. The running semester comes from the date ([New semester](./new-semester.md)).

`/club` and initiatives need an active, unexpired membership. A lapsed `member` row does not count. The bootcamp needs the semester to be added ([Membership](./features/membership.md#the-bootcamp-add-on)).

### Hackathon

Everything hangs off `hackathon`. Non-members can participate.

- Editions, interest list, registration, teams, project submission.
- Weekend schedule (`hackathon_event`) and badge scans.
- Judges (`judge`, `judge_assignment`): applications and approval.
- Judging: room-based, with Devpost import (`judging_*` tables). `judging_project`, `judge_vote` and `hackathon_result` are retired and only hold past editions' results.
- Points and the point store (`apps/api/internal/points`).
- Announcements and acceptance waves.

Event check-in:

- Nobody can be checked into two events that overlap, or two less than 30 minutes apart. Meals are exempt. `points.RecordEventAttendance` (`apps/api/internal/points/attendance.go`) enforces this for pass scans, event codes and manual check-in.
- Each refused attempt is recorded (`hackathon_check_in_flag`, `apps/api/internal/checkin/flags.go`). Organisers see it in full on the hacker's team and decide whether to pull the team from prizes (`judging_entry.prize_ineligible_at`). Judges see only a marker.
- Never show flags to hackers or put them in public or cached payloads.
- A flag survives deletion of the event it names. The organiser view then shows "A deleted event".

`membership.CurrentHackathonID` (`apps/api/internal/membership/hackathon.go`) is the current edition: the one whose dates include now, else the newest by start date. Draft and announced editions never count, so drafting next year does not retarget memberships, portal gates or club check-in.

## Request path (mainweb)

1. `apps/web/proxy.ts` sets Cache-Control, private `no-store` on signed-in routes. It does not set ETags.
2. The browser calls `/api/rpc/*` with generated Connect clients (`lib/rpc/client.tsx`).
3. `lib/rpc/forward.ts` checks the origin and forwards the call to the Go service under `/rpc`. It adds the `x-query-*` identity headers (session token, judge guest cookie, client IP from `X-Forwarded-For`), which only the Next server sets. Server components call Go the same way (`lib/rpc/server.ts`, or `lib/rpc/public.ts` for prerendered pages).
4. Go interceptors run in this order: metrics, failures, authenticate (reads the session row), guards (flood and rate limits, input size cap and markup scrub, cache eviction after a successful write), authorize, protovalidate.
5. Every method has an access option (`packages/contract/proto/query/v1/options.proto`), and the server will not start without one. The levels are `ACCESS_PUBLIC`, `ACCESS_SIGNED_IN`, `ACCESS_SCANNER`, `ACCESS_PROJECT_LEADER`, `ACCESS_ADMIN`, `ACCESS_SUPER_ADMIN` and `ACCESS_INTERNAL` (under `/internal`, for the Next server only). No level skips a role check. See [Security](./operations/security.md).

## Auth

NextAuth v5 (beta) with database sessions. Its adapter (`packages/auth/src/adapter.ts`) stores users, accounts, sessions and sign-in codes through `AuthService` (`packages/contract/proto/query/v1/authjs.proto`, `apps/api/internal/rpc/authjs`). With no `BACKEND_URL` it falls back to JWT sessions.

Providers:

- Google: always on, with PKCE and state.
- Discord: only when both the client id and secret are set. Scope `identify email`, verified email only.
- Email: 6-digit code sent with nodemailer, valid for 10 minutes. A new code deletes the old ones.

## Caching

`apps/api/internal/cache` is an in-memory TTL cache in each Go process. Requests on one instance share it.

- Admin rows are cached for 5 seconds. Staff, project leader and ban lookups are cached for 1 minute (`internal/auth/store.go`).
- A write method lists the key patterns it evicts in its `evicts` option (`options.proto`). Only a successful call evicts. A write without the option evicts nothing.

### Shared Redis (optional)

With `UPSTASH_REDIS_REST_URL` and `UPSTASH_REDIS_REST_TOKEN` set on the Go service, its Cloud Run instances share cache invalidation and some rate limits. It is not set today. To turn it on, see [Environment variables](./operations/environment.md).

- **Cache invalidation.** Values stay in each instance's memory. Each delete is also written to the Redis stream `query:<prefix>:cache:inv`, which every instance polls every 2 seconds. `GetOrSet` catches up first on an instance that has not polled lately. TTLs still apply. Code: `apps/api/internal/cache/bus.go`.
- **Rate limits.** `ratelimit.Shared` (`apps/api/internal/ratelimit/shared.go`) counts in Redis (fixed window, key `query:<prefix>:rl:<id>:<window>`) for low-volume, abuse-prone calls such as interest, sign-in codes and file routes. The per-call limiter and flood guard stay in memory.
- `<prefix>` is `CACHE_PREFIX`, else the Cloud Run service name, else `dev`.
- Redis holds no sessions, tokens, secrets or cached rows.

**Failure.** Each Redis call has a 250 ms timeout and no retry. On error, rate limits fall back to memory (fail open) and the cache keeps working per instance. After a failed poll, the instance drops its whole cache once Redis returns. `redis call failed, falling back to in-memory` is logged at most once a minute.

**Verify.** Change something cached, such as a member's status, and look for a new entry in the `...:cache:inv` stream in Upstash. The `cache` field of `/api/ping` reads the web app's env, not the Go service's, so it does not prove the backend uses Redis.
