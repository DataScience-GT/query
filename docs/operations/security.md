# Security

This page is the map of controls already in the product. It is not a pentest report.

## Authentication and sessions

- Database sessions when Postgres is available; 30-day max age
- Google and Discord use PKCE + state. Do not set `checks: []`
- Email codes: CSPRNG 6-digit, 10-minute TTL, previous codes for that identifier deleted
- Wrong guesses at an email code lock the address out of code sign-in for 15 minutes, doubling each time to 24 hours; any successful sign-in clears it. While locked, the sign-in email carries Auth.js's unguessable one-hour link in place of a code, so the owner can still get in
- Email code requests are capped in the database per client network, per email domain, per address and for the whole deployment. A request any cap refuses is answered as busy, never as sent (see [email](../features/email.md#sign-in-codes-are-separate))
- `allowDangerousEmailAccountLinking` is on so Google/Discord can attach to an existing verified email. That is why CSRF on the OAuth callback must stay on, and why Discord sign-in is refused unless Discord marks the email `verified`
- Redirect callback only allows same-origin URLs
- Discord Linked Roles keep the person's OAuth tokens, encrypted with AES-256-GCM under a key derived from `AUTH_SECRET` (HKDF, its own label, bound to the person), so a role can be taken back when a judge, volunteer or hacker loses it. They are never logged or returned. See [Discord link](../features/discord.md#taking-roles-back)

## Authorization

Roles are rows, not JWT claims.

| Gate | Who |
| --- | --- |
| Signed-in | Any `user` |
| `isScanner` | Any active `admin` including `volunteer`. Hackathon-scoped procedures use `hackathonScanner`, which also refuses a `volunteer` who is not checked in for that edition |
| `isAdmin` | Active admin whose role is **not** `volunteer` |
| `isSuperAdmin` | `super_admin` |
| `isProjectLeader` | Active `project_leader` or staff |

Volunteers can staff check-in desks. They cannot delete editions, grant memberships, or pass `isAdmin`. A volunteer cannot check in a judge row or a hacker pass that is their own (`assertNotSelfCheckIn`), and every judge and volunteer check-in is audited with its method (`scan` or `manual`); an undo logs the previous actor and time, because it clears the stamp.

Draft hackathons are staff-only. Public child queries (`getEvents`, projects, results) call `assertHackathonVisible` and return `NOT_FOUND` (not `FORBIDDEN`) so existence is not leaked.

## Input

`scrubMarkup` in `packages/api/src/trpc.ts`:

- Rejects dangerous tags, inline handlers, `javascript:` URIs
- Does **not** rewrite HTML (rewriting ate prose like `loss<threshold`)
- Drops `__proto__` / `constructor` / `prototype` keys
- Caps nesting (10), object keys (50), array length (2500)
- Mutations must be `application/json` or `multipart/form-data`

Uploads use a 2MB cap and skip recursive scrub so base64 images survive.

SQL is parameterized via Drizzle. Do not concatenate SQL.

## Rate limits and DDoS

In-process token buckets (`middleware/security.ts`):

- Public vs authenticated configs (`RATE_LIMITS`)
- Signed-in callers are keyed by **user id**, not NAT IP (a 2000-person venue shares one address)
- Anonymous callers use `ip:` + resolved client IP
- Violation backoff decays after 10 minutes of good behavior so one bad afternoon does not lock someone for the event
- Stores are capped and swept so they cannot grow without bound

`TRUSTED_PROXY_HOPS` must match the number of proxies that append `X-Forwarded-For`. Wrong hops = spoofable IP or everyone sharing the load balancer’s address.

## HTTP

Mainweb (`next.config.mjs` + `proxy.ts`):

- HSTS preload
- CSP enforced in production (`CSP_ENFORCE=true` in `apphosting.yaml`, build-time); Report-Only without it. Violations go to `report-uri /api/csp-report`
- Stripe hosts allowed in `script-src` / `connect-src` / `frame-src`; `wasm-unsafe-eval` + `fastly.jsdelivr.net` (connect) + `media-src data:` for the QR scanner
- Authenticated route prefixes: `Cache-Control: private, no-store`
- Proxy **does not** generate pathname ETags (that froze pages for a year after deploy)

Hacklytics Hosting sets `X-Content-Type-Options: nosniff` and long-cache for hashed assets. `sw.js` is no-store.

## Payments

- Amounts come from `pricing.ts`, not the client
- Webhook and reconcile ignore charges above `MAX_MEMBERSHIP_CHARGE_CENTS`
- One `user_account_link` per user and per payment (unique indexes) so double-tab linking cannot double-renew
- Membership grant is server-side after a verified email or a verified Stripe customer email

## Audit

`audit_logs` stores `action`, optional `userId`, `resourceId`, JSON metadata, and `security_severity` (`info` / `warn` / `critical`). Staff read them via `audit.list`. Security middleware can append events (rate limit, oversized payload).

## Secrets

Never commit `.env`. App Hosting injects Secret Manager values. GitHub deploy uses `FIREBASE_SERVICE_ACCOUNT_DSGT_WEBSITE`. CodeQL + dependency review run on `main`/`dev`.

## What this does not do

- In-memory rate limits and caches are **per Cloud Run instance**, not global
- CSP is enforced in production; local builds and previews without `CSP_ENFORCE=true` are Report-Only
- Consumer Gmail is a quota and reputation constraint for mass mail, not an application bug
