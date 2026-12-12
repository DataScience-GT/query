# Security

This page is the map of controls already in the product. It is not a pentest report.

## Authentication and sessions

- Database sessions, stored through the Go `AuthService` adapter; 30-day max age
- Google and Discord use PKCE + state. Do not set `checks: []`
- Email codes: CSPRNG 6-digit, 10-minute TTL, previous codes for that identifier deleted
- Wrong guesses at an email code lock the address out of code sign-in for 15 minutes, doubling each time to 24 hours; any successful sign-in clears it. While locked, the sign-in email carries Auth.js's unguessable one-hour link in place of a code, so the owner can still get in
- Email code requests are capped in the database per client network, per email domain, per address and for the whole deployment. A request any cap refuses is answered as busy, never as sent (see [email](../features/email.md#sign-in-codes-are-separate))
- `allowDangerousEmailAccountLinking` is on so Google/Discord can attach to an existing verified email. That is why CSRF on the OAuth callback must stay on, and why Discord sign-in is refused unless Discord marks the email `verified`
- Redirect callback only allows same-origin URLs
- Discord Linked Roles keep the person's OAuth tokens, encrypted with AES-256-GCM under a key derived from `AUTH_SECRET` (HKDF, its own label, bound to the person), so a role can be taken back when a judge, volunteer or hacker loses it. They are never logged or returned. See [Discord link](../features/discord.md#taking-roles-back)

## Authorization

Roles are rows, not JWT claims.

| Access level (`options.proto`) | Who |
| --- | --- |
| `ACCESS_SIGNED_IN` | Any `user` |
| `ACCESS_SCANNER` | Any active `admin` including `volunteer`. Hackathon-scoped methods also call `Desk.RequireHackathonScanner` (`sites/backend/internal/checkin/desk.go`), which refuses a `volunteer` who is not checked in for that edition |
| `ACCESS_ADMIN` | Active admin whose role is **not** `volunteer` |
| `ACCESS_SUPER_ADMIN` | `super_admin` |
| `ACCESS_PROJECT_LEADER` | Active `project_leader` or staff |

Volunteers can staff check-in desks. They cannot delete editions, grant memberships, or pass `ACCESS_ADMIN`. A volunteer cannot check in a judge row or a hacker pass that is their own (`checkin.AssertNotSelfCheckIn`), and every judge and volunteer check-in is audited with its method (`scan` or `manual`); an undo logs the previous actor and time, because it clears the stamp.

Draft hackathons are staff-only. Public child reads (events, projects, results) call `hackathoncontent.RequireVisible` (`sites/backend/internal/rpc/hackathoncontent`) and answer `not_found` (not `permission_denied`) so existence is not leaked.

## Input

`guard.Scrub` (`sites/backend/internal/guard/scrub.go`), run by the guards interceptor on every method whose input is not an upload:

- Rejects dangerous tags, inline handlers, `javascript:` URIs
- Does **not** rewrite HTML (rewriting ate prose like `loss<threshold`)
- Drops `__proto__` / `constructor` / `prototype` keys
- Caps nesting (10), object keys (50), array length (2500)
- Other content types are refused by the Connect handler

Uploads use a 2MB cap and skip recursive scrub so base64 images survive.

SQL is parameterized: every query is a sqlc-generated function over pgx in `sites/backend/db/queries`. Do not concatenate SQL.

## Rate limits and DDoS

In-process token buckets (`sites/backend/internal/ratelimit`, applied by the guards interceptor in `internal/rpc/guards.go`):

- Public vs authenticated configs (`ratelimit.Public`, `ratelimit.Authenticated`)
- Signed-in callers are keyed by **user id**, not NAT IP (a 2000-person venue shares one address)
- Anonymous callers use `ip:` + resolved client IP
- Violation backoff decays after 10 minutes of good behavior so one bad afternoon does not lock someone for the event
- Stores are capped and swept so they cannot grow without bound

`TRUSTED_PROXY_HOPS` (read by `sites/mainweb/lib/rpc/client-ip.ts`, which hands Go the resolved address) must match the number of proxies that append `X-Forwarded-For`. Wrong hops = spoofable IP or everyone sharing the load balancer’s address.

## HTTP

Mainweb (`next.config.mjs` + `proxy.ts`):

- HSTS preload
- CSP enforced in production (`CSP_ENFORCE=true` in `apphosting.yaml`, build-time); Report-Only without it. Violations go to `report-uri /api/csp-report`, which forwards them to the Go service to be logged
- Stripe hosts allowed in `script-src` / `connect-src` / `frame-src`; `wasm-unsafe-eval` + `fastly.jsdelivr.net` (connect) + `media-src data:` for the QR scanner
- Authenticated route prefixes: `Cache-Control: private, no-store`
- Proxy **does not** generate pathname ETags (that froze pages for a year after deploy)

Hacklytics Hosting sets `X-Content-Type-Options: nosniff` and long-cache for hashed assets. `sw.js` is no-store.

## Caller check

Cloud Run admits any identity with `run.routes.invoke`, which includes every project owner and editor, and Go trusts the `x-query-*` identity headers and serves `/internal` (it can mint a session for any user). So `callerGate` (`cmd/server/caller.go`) refuses, with 403 and before any handler, every request whose `X-Serverless-Authorization` token is not from the service account in `BACKEND_ALLOWED_CALLER`. Cloud Run verifies that token and strips its signature before the container sees it, so Go reads the payload (`sub`, or a verified `email`) and relies on Cloud Run for the rest. `/healthz` and `/healthz/db` (answers only `ok` or `unavailable`) stay open for probes. Every other route, webhooks, cron and metrics included, arrives through mainweb with its token. A local run skips the check.

## Payments

- Amounts come from `sites/backend/internal/membership/pricing.go`, not the client
- Webhook and reconcile ignore charges above `MaxMembershipChargeCents`
- One `user_account_link` per user and per payment (unique indexes) so double-tab linking cannot double-renew
- Membership grant is server-side after a verified email or a verified Stripe customer email

## Audit

`audit_logs` stores `action`, optional `userId`, `resourceId`, JSON metadata, and `security_severity` (`info` / `warn` / `critical`). The Go service only writes them (`sites/backend/internal/audit` for admin actions, `internal/guard` for rate-limit and oversized-input events; routine rows are pruned, critical ones kept longer). No RPC or page lists them, so read the table directly. The guards append the security events.

## Secrets

Never commit `.env`. App Hosting injects Secret Manager values. GitHub deploy uses `FIREBASE_SERVICE_ACCOUNT_DSGT_WEBSITE`. CodeQL + dependency review run on `main`/`dev`.

## What this does not do

- In-memory rate limits and caches are **per Cloud Run instance**, not global
- CSP is enforced in production; local builds and previews without `CSP_ENFORCE=true` are Report-Only
- Consumer Gmail is a quota and reputation constraint for mass mail, not an application bug
