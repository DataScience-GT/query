# `@query/auth`

NextAuth v5 configuration for the portal, in `packages/auth`.

`apps/web` mounts the handlers at `app/(portal)/api/auth/[...nextauth]/route.ts` (`basePath: "/api/auth"`). Sign-in is at `/login` and errors land on `/auth/error`. Email codes are entered on `/verify`, which calls `/api/auth/verify-email`.

## Exports

| Export | From |
| --- | --- |
| `auth`, `signIn`, `signOut`, `handlers` | `src/auth.ts` |
| `authConfig` | `src/config.ts` |
| `adapter` | `src/adapter.ts` |
| `discordLoginEnabled`: whether Discord sign-in is registered, read by the provider list and `/login` | `src/discord.ts` |
| `runCodeRequest`, `emailSignInLimited` | `src/sign-in-attempt.ts`, `src/email-limit.ts` |
| `classifyMailError`, `isMailLimited` | `src/mail-limit.ts`, as `@query/auth/mail-limit` |
| Go service client | `src/backend.ts`, as `@query/auth/backend` |

`src/email-shell.ts` has `renderShell` and `escapeHtml`, the HTML card for the sign-in emails.

## Sessions

With `BACKEND_URL` set, sessions are database sessions stored by the Go service (`maxAge` 30 days, `updateAge` 24 hours). Without it, NextAuth falls back to JWT so the app still boots.

`trustHost: true` lets the app run behind a proxy. `AUTH_URL` and `NEXTAUTH_URL` must still equal the public origin.

The `session` callback copies only `user.id`. Do not add judge or admin flags to it, because it runs on every request for every attendee. Read them from `UserService.GetPortalContext` or `JudgeService.IsJudge`.

## Providers

All providers find the account by email, ignoring case.

### Google

Always registered. `allowDangerousEmailAccountLinking: true` lets a Google identity attach to an existing account with the same email, so the `signIn` callback refuses unless Google reports `email_verified: true`.

CSRF protection is PKCE + state. Never empty `checks`: with email linking, a forged callback could take over an account.

### Discord

Registered only when `DISCORD_CLIENT_ID` and `DISCORD_CLIENT_SECRET` are both set. It is the same Discord application as the [role link flow](../features/discord.md). Email linking and PKCE + state work as for Google.

Register this redirect URI on the application, next to the link flow's `/api/discord/callback`:

```
https://<public-origin>/api/auth/callback/discord
```

- Verified email only. The `signIn` callback refuses unless Discord's profile has `verified: true` and an email. Without this, anyone could attach an address they never confirmed to the member who owns it.
- No roles from sign-in. The scope is `identify email` (`DISCORD_LOGIN_SCOPE`), never `role_connections.write`. Sign-in writes no `hackathon_participants.discord_*`. Roles come only from the link flow after acceptance.

`packages/auth/src/__tests__/discord.test.ts` and `config.test.ts` pin both rules.

### Email code

The user gets a 6-digit code (`crypto.randomInt`), valid for 10 minutes and stored as `custom:<code>` in `verificationToken`. `AuthService.IssueCode` (`apps/api/internal/rpc/authjs/code.go`) stores it:

- A new code deletes the address's older ones, so repeated requests cannot stack valid codes.
- One code email per address per minute. A repeat inside the minute sends nothing and keeps the live code.
- An advisory lock on the address (`AuthLockIdentifier`) serialises parallel requests.
- Requests are also capped per IP, per address, overall per hour and per day.
- If the send fails, `AuthService.DiscardCode` deletes the new code so a retry can send.

Wrong guesses:

- A code dies after 5 wrong guesses.
- 20 wrong guesses in 24 hours lock the address out of codes for 15 minutes. Each later lock doubles, up to 24 hours.
- A locked address gets a sign-in link instead of a code. The link works once, for 1 hour.
- A successful sign-in clears the lock (`AuthService.ClearFailures`).

SMTP settings and the from address come from env ([Environment](../operations/environment.md)).

GitHub sign-in was removed. `/api/auth/signin/github` and `/api/auth/callback/github` redirect to `/login`, which tells people to sign in with the same email.

## Mail limits

The Go service sends acceptances, announcements and judging notices ([Email](../features/email.md)). This package sends only the sign-in code and link.

`isMailLimited` recognises a send that failed because the account is out of quota or throttled. The sign-in hook then reports it to the route instead of throwing, and `recordEmailLimit` (`src/email-limit.ts`) records it so `/login` stops offering a code for a while. See [when the mail account is out of quota](../features/email.md#when-the-mail-account-is-out-of-quota).

Production sends from consumer Gmail, about 500 recipients a day, shared with acceptance and announcement mail. For that reason the server caps an acceptance wave at 500, and the admin UI at 200 (`MASS_EMAIL_BATCH`). To switch providers, change only env: host, user, password secret and a verified `EMAIL_FROM`.

## Adapter

`src/adapter.ts` is an Auth.js adapter over the Go `AuthService` (`packages/contract/proto/query/v1/authjs.proto`, handlers in `apps/api/internal/rpc/authjs/`), which reads and writes `user`, `account`, `session` and `verificationToken`.

Calls go through `src/backend.ts` with the service identity (`INTERNAL_PREFIX`), never a browser's. `useVerificationToken` deletes and returns the row in one statement, so a link works once. Without `BACKEND_URL` the adapter is `undefined`.

## Peer dependency

`next >= 15`.
