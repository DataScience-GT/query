# Security

## Authentication and sessions

- Database sessions, stored through the Go `AuthService` adapter; 30-day max age.
- Google and Discord use PKCE and state. Do not set `checks: []`.
- Email codes: random 6-digit, valid 10 minutes. A new code deletes the old ones.
- Too many wrong guesses lock an address out of code sign-in for 15 minutes, doubling each time up to 24 hours. Any successful sign-in clears it. While locked, the sign-in email carries Auth.js's one-hour link instead of a code, so the owner can still get in.
- Code requests are capped per client network, email domain, address and deployment. A capped request is answered as busy, never as sent ([email](../features/email.md#sign-in-codes-are-separate)).
- `allowDangerousEmailAccountLinking` is on so Google and Discord attach to an existing verified email. Keep CSRF protection on the OAuth callback, and keep refusing Discord sign-in unless Discord marks the email `verified`.
- The redirect callback and the login/verify screens share `safeCallback`: only a same-origin path is honoured, including after Auth.js prefixes the site origin.
- Discord linking stores the person's OAuth tokens so roles can be removed later. They are encrypted with AES-256-GCM under a key derived from `AUTH_SECRET` (HKDF, bound to the person) and never logged or returned. See [Discord link](../features/discord.md#taking-roles-back).

## Authorization

Roles are database rows, not JWT claims.

| Access level (`options.proto`) | Who                                                                                                                                                                                                    |
| ------------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `ACCESS_SIGNED_IN`             | Any `user`                                                                                                                                                                                             |
| `ACCESS_SCANNER`               | Any active `admin`, including `volunteer`. Hackathon methods also call `Desk.RequireHackathonScanner` (`apps/api/internal/checkin/desk.go`), which refuses a volunteer not checked in for that edition |
| `ACCESS_ADMIN`                 | Active `super_admin`, `admin` or `moderator`                                                                                                                                                           |
| `ACCESS_SUPER_ADMIN`           | `super_admin`                                                                                                                                                                                          |
| `ACCESS_PROJECT_LEADER`        | Active `project_leader` or staff                                                                                                                                                                       |

- `bug_tester` is read-only: it passes `ACCESS_SCANNER` and `ACCESS_ADMIN` for reads, and every write at those levels is refused. Judging results and lists of people are for staff only; see [Admin tools](../features/admin.md#roles).
- Volunteers can staff check-in desks but cannot delete editions, grant memberships or pass `ACCESS_ADMIN`.
- A volunteer cannot check in their own judge row or hacker pass (`checkin.AssertNotSelfCheckIn`).
- Every judge and volunteer check-in is audited with its method (`scan` or `manual`). An undo clears the stamp, so it logs the previous actor and time.
- Draft hackathons are staff-only. Public reads of events, projects and results call `hackathoncontent.RequireVisible` and answer `not_found`, not `permission_denied`, so existence does not leak.

## Input

`guard.Scrub` (`apps/api/internal/guard/scrub.go`) runs on every method except uploads:

- Rejects dangerous tags, inline handlers and `javascript:` URIs. It never rewrites text, so prose like `loss<threshold` survives.
- Drops `__proto__`, `constructor` and `prototype` keys.
- Caps nesting at 10, object keys at 50 and arrays at 2500.

Request size caps: 100 KiB, 2 MiB for image uploads, 12 MiB for text uploads (a 10 MB file). Uploads are not scrubbed; they are only ever rendered escaped.

All SQL goes through sqlc-generated, parameterized functions over pgx (`apps/api/db/queries`). Do not concatenate SQL.

## Rate limits and DDoS

In-process token buckets (`apps/api/internal/ratelimit`, applied in `internal/rpc/guards.go`):

- Separate public and authenticated limits (`ratelimit.Public`, `ratelimit.Authenticated`).
- Signed-in callers are keyed by user id, so a venue sharing one IP does not share one limit. Anonymous callers are keyed by `ip:`.
- Violation backoff decays after 10 minutes of good behavior.
- Anonymous calls also pass a flood guard (`DDOS_*` variables).
- Stores are capped and swept.

`TRUSTED_PROXY_HOPS` (read by `apps/web/lib/rpc/client-ip.ts`) must equal the number of proxies that append `X-Forwarded-For`. Wrong hops means a spoofable IP, or everyone sharing the load balancer's address.

## HTTP

Web app (`next.config.mjs`, `proxy.ts`):

- HSTS preload.
- CSP is enforced when `CSP_ENFORCE=true` (set in `apphosting.yaml` at build), Report-Only otherwise. Violations go to `/api/csp-report`, which the Go service logs.
- The QR scanner needs `wasm-unsafe-eval`, `fastly.jsdelivr.net` in `connect-src` and `media-src data:`.
- Signed-in route prefixes send `Cache-Control: private, no-store`.
- `proxy.ts` must not generate pathname ETags: that once froze pages for a year after a deploy.

Hacklytics Hosting sends `X-Content-Type-Options: nosniff`, `X-Frame-Options: SAMEORIGIN` and `Referrer-Policy: strict-origin-when-cross-origin`, long caching for hashed assets and no caching for `sw.js`.

## Caller check

Cloud Run admits any identity with `run.routes.invoke`, including every project owner and editor. Go trusts the `x-query-*` identity headers and serves `/internal`, which can create a session for any user. So Go checks the caller itself (`cmd/server/caller.go`):

- Every request needs a Google identity token from the service account in `BACKEND_ALLOWED_CALLER`, sent in `X-Query-Caller-Token`. Go verifies its signature, expiry, audience and issuer. Anything else gets 403 before any handler runs.
- The web app sends the same token in `X-Serverless-Authorization` for Cloud Run.
- An unset `BACKEND_ALLOWED_CALLER` refuses everything.
- `/healthz` and `/healthz/db` stay open for probes.
- Local runs (`AUTH_URL` starting `http://`) skip the check.

## Audit

`audit_logs` stores `action`, optional `user_id` and `resource_id`, JSON `metadata` and `severity` (`info`, `warn`, `critical`). Admin actions and rate-limit or oversized-input events write to it. No page or RPC lists it, so read the table directly. Retention is in [Data retention](./data-retention.md).

## Secrets

Never commit `.env`. App Hosting and Cloud Run get secrets from Secret Manager. The Hosting deploy uses the `FIREBASE_SERVICE_ACCOUNT_DSGT_WEBSITE` GitHub secret; the backend deploy uses Workload Identity Federation, with no key. CodeQL and dependency review run on `main` and `dev`.

## Limits

- Caches, the per-call rate limits and the flood guard are per Cloud Run instance. [Shared Redis](../architecture.md#shared-redis-optional), when on, shares only cache invalidation and the limits on a few abuse-prone calls.
- Local builds and previews without `CSP_ENFORCE=true` only report CSP violations.
