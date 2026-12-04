# Email

The site sends email for sign-in codes, hackathon acceptances and announcements, club decisions, and judging notices. This page covers how mail leaves the app, how mass sends are kept inside what the mail account and the host can take, and which send is resumable. Organisers use the sends. Developers adding a template or a new bulk send should follow the pattern here.

Provider setup (SMTP host, user, password, `EMAIL_FROM`) is in [`@query/auth`](../packages/auth.md) and [Environment](../operations/environment.md).

## Why limits exist

Production sends through a consumer Gmail account, about 500 recipients a day, shared with sign-in codes. A wave sized at the whole quota would leave no room for people signing in for the rest of the day. The host (Cloud Run) also kills a request at 300 seconds. So every bulk send is bounded, concurrent but not unlimited, and recorded per recipient so a killed request can be resumed without mailing anyone twice.

Switching to a bulk provider is a config change. Point `EMAIL_SERVER_*` and `EMAIL_FROM` at it and raise the limits below.

## How a message is sent

`packages/auth/src/email.ts`.

- `Mailer` owns one process-wide pooled SMTP transport (`pool: true`), built on first send. `EMAIL_MAX_CONNECTIONS` (default 5) and `EMAIL_MAX_MESSAGES` (default 100) tune it. A transport per message paid a full connect and login for every recipient.
- Every template calls `sendTransactionalEmail`, which hands a `TransactionalEmail` (`email`, `subject`, `heading`, `paragraphs`, optional `ctaLabel` and `ctaUrl`) to `mailer.send`. That function renders the shared HTML shell (`email-shell.ts`: a white card on a light ground, everything left-aligned, tables and inline styles only; the sign-in code and link emails use it too) and a plain-text alternative. The Hacklytics shell in `email.ts` is the only other look. Paragraphs are escaped and wrapped, so a name or an organiser's text cannot become markup. A link is only ever added through `ctaUrl`.
- The sender is `EMAIL_FROM`, default `noreply@datasciencegt.org`.

Templates:

| Function | Sent when |
| --- | --- |
| `sendAcceptanceEmail` | Participant accepted to a hackathon |
| `sendAnnouncementEmail` | Organiser announcement |
| `sendRegistrationOpenEmail` | Registration opens, to the interest list |
| `sendJudgeApprovedEmail`, `sendJudgeAddedEmail` | Judge approved or added |
| `sendVolunteerApprovedEmail`, `sendVolunteerDeclinedEmail` | Volunteer application approved or declined (Hacklytics look for a Hacklytics edition) |
| `sendJudgingTimesPostedEmail` | Judging itinerary published |
| `sendResultsPublishedEmail` | Results published |
| `sendJudgingClaimEmail` | Claim link for a Devpost-imported team member |
| `sendInitiativeDecisionEmail` | Club project application or proposal decided |
| `sendSubteamApplicationEmail` | Subteam application received, accepted or rejected |

### Sign-in codes are separate

The email sign-in code is sent by the NextAuth Nodemailer provider in `packages/auth/src/config.ts`, not by `Mailer`. It builds its own transport from the same `EMAIL_SERVER_*` settings, so it shares the account but not the pool. The code is 6 digits from `randomInt`, expires in 10 minutes, and replaces any earlier code for that address. One code email goes out per address per minute: a repeat inside that minute sends nothing and the live code stays valid. An advisory lock per address stops parallel requests from each sending one.

Codes are capped per hour in `auth_code_throttle`, in the order a request meets them: the client's network (an IPv4 /24 or IPv6 /48, 40) and the address's domain (20, or 120 for any `.edu` and the big mail providers), both only for an address with no account yet, so made-up addresses at a school cannot lock out the people who sign in there and a venue's shared wifi cannot lock out the people who applied. An address that has an account is held to a network bucket of its own instead (`ip-known:`, 150), which keeps a venue working but stops one network taking the whole 300 an hour with accounts made on a catch-all domain, the address (5), a share of the deployment's hour for addresses with no account (200), then the deployment (300), which leaves at least 100 an hour for people who have signed in before, and last 400 a UTC day for the whole deployment (`*daily*`), because the mailbox sends about 500 a day and shares them with acceptances and reminders. Codes and links count alike. A refused cap rolls back the slots already taken. Only the first caps are about who is asking, so one client reaches its limit before it can spend what everyone else needs. The network comes from the route (`runCodeRequest`, using `resolveClientIp` and `TRUSTED_PROXY_HOPS`), not from a header the caller can set. When any cap refuses, the route answers 429 with the error `CodesBusy` and `/login` says email codes are busy and offers Google or Discord, instead of reporting a code sent.

Guessing is bounded per address, in the same table. A code survives 5 wrong guesses, and 20 wrong guesses across reissued codes lock the address out of `/api/auth/verify-email` and of new codes: first for 15 minutes, then twice as long each time it comes round again, to a day. Failures count afresh after each lock, so the guesses an address allows in a day stay few, and a code is still 6 digits. Anyone can ask for a code for any address and guess at it, so the lock must not outlast the guesser's effort by a day: it ends by itself, and a successful sign-in by any method (the right code, or the Google or Discord sign-in event) clears it and starts the backoff over (`clearFailures`). While an address is locked, asking for a code sends Auth.js's own sign-in link instead of a code (`sendVerificationRequest` gets its `url`): the token in it cannot be guessed, so it needs no guess limit, and it works once for an hour. That email counts against the same hourly caps as a code, the code route stays shut, and the route answers the page with `notice=CodesPaused`, so `/login` and `/verify` say a link was sent instead of waiting for a code. Opening the link signs in and clears the lock, so a stranger cannot keep an owner out of an address they can still read. A mail scanner that opens links before the owner does will spend the link; the owner asks again.

## When the mail account is out of quota

Gmail answers a spent daily quota with `550 5.4.5 Daily user sending quota exceeded`, and a login burst with `454 4.7.0 Too many login attempts`. Every send after that fails the same way until the account recovers, so none of them is a bad address.

`classifyMailError` (`packages/auth/src/mail-limit.ts`, exported as `@query/auth/mail-limit`) reads the fields nodemailer puts on an SMTP failure (`responseCode`, `response`, `command`, `message`) and answers `"limited"` or `"other"`. Limited is the account: the enhanced status `5.4.5`, wording about the sending quota, limit or rate, "too many login attempts", any `421`, or a `450`, `451`, `452` or `454` at a step other than `RCPT TO`. A refusal at `RCPT TO` is about one recipient (a full mailbox is `452 4.2.2`), so only the wording about our own quota counts there. Everything else, including a wrong password and a refused connection, is `"other"`. The tests run it on errors nodemailer builds from a scripted SMTP server.

What each caller does with a limited send:

- **Mass sends** (`sendMassAcceptanceEmails`, announcement `sendBatch`, `notifyRegistrationOpen`, `sendClaimEmails`) pass a `shouldStop` to `forEachWithConcurrency`, so no new send starts once one is limited. The result carries `limited: true` beside what did go out, rather than throwing, so the page keeps its counts. People not reached are left as they were: acceptance and claim-link rows stay unstamped, and announcement and interest-list rows get their claim handed back. They are not marked failed, which would drop them for good. A retry mails exactly them. `sendMassAcceptanceEmails` also returns `notEmailed`.
- **`sendTestToMe`** returns `{ limited: true, sentTo: null }`.
- **Sign-in codes**: the hook calls `markEmailLimited()` and returns instead of throwing, because Auth.js reduces anything thrown there to `error=Configuration`. The route answers 429 with `error=EmailLimited`, distinct from `CodesBusy`.

The admin pages and the login and verify pages show `EmailLimitDialog` (`packages/ui`): "Hey!", "We've hit our email limit for now. Come back in an hour, please.", and a "Let's roll" button. `useEmailLimitDialog` keeps its state locally, so it needs no host. The admin sends show "Sending X of Y" while they run and end with a summary that says who was not mailed and how to finish.

The judging itinerary and results notices and the application reminders do not stop early. They run after a commit with nobody watching, so there is no one to tell, and they log each failure.

## Fan-out

`packages/api/src/services/fanout.ts`.

- `forEachWithConcurrency(items, limit, worker, shouldStop?)` runs a bounded number of workers at once. The worker must catch its own errors, because a rejection aborts the rest. `shouldStop` is asked before each item starts; running items finish.
- `emailConcurrency()` returns `EMAIL_MAX_CONNECTIONS` (default 5, minimum 1), matching the pool. More would only queue inside nodemailer.

Sequential sends outran 300 seconds at a few hundred recipients; the pool width fixes that without opening more connections than the provider tolerates.

## Limits

| Limit | Value | Where |
| --- | --- | --- |
| Recipients per acceptance request | 200 (`MASS_EMAIL_BATCH`) | `services/email-limits.ts`, used by `sendMassAcceptanceEmails` and the attendees table, which sends in chunks of this size |
| Recipients per announcement request | 500 | `MAX_RECIPIENTS_PER_CALL` in `hackathon/announce.ts`. `hackathon/interest.ts` has its own constant of 500 for the registration-open mail |
| Acceptance wave size | 1 to 500 | `acceptWave` in `hackathon/admin.ts`. The admin UI limits a wave to 200 (`MASS_EMAIL_BATCH`); the comment in `admin.ts` saying the two match is wrong |
| Claim timeout | 15 minutes | A claimed but unsent recipient can be claimed again after this, so a killed request does not strand rows |
| Announcement test sends | 3 burst, then 1 per 10s per admin | `sendTestToMe` |
| Subject, heading, body | 200, 200, 5000 characters | `messageInput` |
| Button label | 60 characters. A button needs both a label and an http(s) link, or neither | `announce.ts` |
| SMTP pool | 5 connections, 100 messages each | `EMAIL_MAX_CONNECTIONS`, `EMAIL_MAX_MESSAGES` |

`MASS_EMAIL_BATCH` is exported from `@query/api/email-limits` so the browser and the procedure agree. If the chunk were larger than the procedure accepts, every send would fail validation.

## Resumable sends

Two of the bulk sends are built so a closed tab, a deploy, or a Cloud Run timeout does not repeat or lose mail.

### Announcements

```mermaid
flowchart LR
  A["Admin composes announcement<br/>hackathon.createAnnouncement"] --> B["Audience frozen into<br/>recipient rows"]
  B --> C["sendBatch claims up to 500<br/>unsent rows in one UPDATE"]
  C --> D["forEachWithConcurrency<br/>width = EMAIL_MAX_CONNECTIONS"]
  D --> E["Mailer pooled SMTP send"]
  E -- ok --> F["sentAt stamped"]
  E -- bad address --> G["failedAt stamped, skipped on retry"]
  E -- out of quota --> L["stop, release the claim,<br/>return limited: true"]
  F --> H{"remaining > 0?"}
  G --> H
  H -- yes --> C
  H -- no --> I["done"]
```

Composing and sending are two steps (`routers/hackathon/announce.ts`). `createAnnouncement` freezes the message and the audience. `sendBatch` (admin) claims the next batch of unsent rows, sends them, and returns `{ sent, failed, limited, remaining, done }`. The client calls it until `done`. The claim is one atomic UPDATE, so two overlapping requests get different rows rather than the same ones. A failed address is stamped and not retried on every batch, which would stall the loop on a permanent bounce.

Audiences: `interested`, `registered`, `approved`, `checked_in`, `not_accepted`, `waitlisted`, `rejected`. Rejected and waitlisted participants are left out of `registered` (pending, approved, checked in), `approved` and `checked_in`, so "see you this weekend" never reaches someone turned down. `interested` is the interest list as is. An announcement can be in-app only, which writes recipient rows already marked delivered. Hackers see the latest three announcements on their event page.

### Acceptance and registration-open

`sendMassAcceptanceEmails` stamps `acceptance_email_sent_at` on each participant immediately after their message. A rerun skips stamped people unless `resend` is set, which is how a killed batch is resumed. `notifyRegistrationOpen` (interest list, admin) claims and stamps per recipient the same way and refuses to send unless the edition is `open` or `in_progress`.

Judging notices (`services/judging/notify.ts`, `judging.hacker`) send one message per unique address (`uniqueAddresses`), using the account email for linked people and the Devpost email otherwise. They run after the publish commits, log failures, and never fail the publish. Claim emails stamp `sent_at` per message.

## Rules for any new send

1. Build the message with `sendTransactionalEmail` or a new template next to the others in `email.ts`. Do not write HTML in a router.
2. Send after the database write commits, never inside the transaction, and catch the error. Club decision emails (`subteam.ts`, `initiative.ts`) log a failure and keep the decision.
3. For more than a few recipients, use `forEachWithConcurrency(items, emailConcurrency(), ...)` and a per-recipient marker written right after each send. In the catch, check `isMailLimited(error)` first: set a flag, stop starting sends, leave the recipient unmarked, and return `limited` to the page.
4. Cap the request size and say where the cap is documented.

## Code and tests

| What | Where |
| --- | --- |
| Mailer and templates | `packages/auth/src/email.ts` |
| Shared HTML shell | `packages/auth/src/email-shell.ts` |
| Quota classifier | `packages/auth/src/mail-limit.ts` |
| Popup | `packages/ui/src/EmailLimitDialog.tsx` |
| Sign-in code | `packages/auth/src/config.ts` |
| Fan-out | `packages/api/src/services/fanout.ts` |
| Batch size | `packages/api/src/services/email-limits.ts` |
| Bulk sends | `packages/api/src/routers/hackathon/announce.ts`, `admin.ts`, `interest.ts`, `packages/api/src/services/judging/notify.ts` |
| Tests | `services/fanout.test.ts`, `.internal-tests/announcements.test.ts`, `hackathon-interest.test.ts`, `hackathon-admin-edge.test.ts`, `packages/auth/src/mail-limit.test.ts`, `email-shell.test.ts` |
